package embed

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"sync"

	"github.com/sugarme/tokenizer"
	"github.com/sugarme/tokenizer/pretrained"
	ort "github.com/yalue/onnxruntime_go"
)

// DefaultMaxTokens is the default for ONNXConfig.MaxTokens. The model was
// trained on sequences of at most 128 tokens, far longer than a Claim.
const DefaultMaxTokens = 128

// ONNXConfig locates the files an ONNX embedder needs. None of them is in
// the binary: see `make embed-model` and docs/research/embeddings-spike.md.
type ONNXConfig struct {
	// RuntimePath is the ONNX Runtime shared library: libonnxruntime.so,
	// libonnxruntime.dylib or onnxruntime.dll. It is loaded at run time, so
	// building the app does not need it.
	RuntimePath string
	// ModelPath is a sentence-transformers model exported to ONNX, whose first
	// output is the last hidden state, shaped [batch, tokens, dim].
	ModelPath string
	// TokenizerPath is the model's Hugging Face tokenizer.json.
	TokenizerPath string
	// Prefix is prepended to every text. E5 models expect "query: ";
	// paraphrase-multilingual-MiniLM-L12-v2 expects none.
	Prefix string
	// MaxTokens truncates longer texts. Zero means DefaultMaxTokens.
	MaxTokens int
	// Threads caps the CPU threads one run uses. Zero lets ONNX Runtime pick
	// one per physical core.
	Threads int
}

// RuntimeLibrary is the file name of the ONNX Runtime shared library on this
// operating system.
func RuntimeLibrary() string {
	return runtimeLibrary(runtime.GOOS)
}

func runtimeLibrary(goos string) string {
	switch goos {
	case "windows":
		return "onnxruntime.dll"
	case "darwin":
		return "libonnxruntime.dylib"
	default:
		return "libonnxruntime.so"
	}
}

// ONNX is the app's Embedder: a sentence-transformers model run by ONNX
// Runtime, with mean pooling. It is safe for concurrent use; runs are
// serialized, and each run already uses every core.
//
// Each text goes through the model on its own. The int8 model quantizes
// activations with a scale computed over the whole input tensor, so in a
// padded batch a text's vector would depend on its neighbors (cosine 0.976
// against the same text alone). A Claim must get the same vector every time.
// Batching would save little: about 7 ms instead of 9 ms per Claim.
type ONNX struct {
	cfg    ONNXConfig
	inputs []string
	output string
	padID  int64

	mu   sync.Mutex // guards tk and sess
	tk   *tokenizer.Tokenizer
	sess *ort.DynamicAdvancedSession
}

var _ Embedder = (*ONNX)(nil)

// NewONNX loads the runtime, the model and the tokenizer. Call Close when
// done.
func NewONNX(cfg ONNXConfig) (*ONNX, error) {
	if cfg.MaxTokens == 0 {
		cfg.MaxTokens = DefaultMaxTokens
	}
	if cfg.MaxTokens < 2 || cfg.Threads < 0 {
		return nil, fmt.Errorf("embed: invalid config: MaxTokens %d, Threads %d", cfg.MaxTokens, cfg.Threads)
	}
	for _, p := range []string{cfg.RuntimePath, cfg.ModelPath, cfg.TokenizerPath} {
		if _, err := os.Stat(p); err != nil {
			return nil, fmt.Errorf("embed: %w", err)
		}
	}
	tk, err := pretrained.FromFile(cfg.TokenizerPath)
	if err != nil {
		return nil, fmt.Errorf("embed: load tokenizer: %w", err)
	}
	if err := acquireRuntime(cfg.RuntimePath); err != nil {
		return nil, err
	}
	e, err := openSession(cfg, tk)
	if err != nil {
		releaseRuntime()
		return nil, err
	}
	return e, nil
}

func openSession(cfg ONNXConfig, tk *tokenizer.Tokenizer) (*ONNX, error) {
	ins, outs, err := ort.GetInputOutputInfo(cfg.ModelPath)
	if err != nil {
		return nil, fmt.Errorf("embed: read model: %w", err)
	}
	if len(outs) == 0 {
		return nil, errors.New("embed: model has no outputs")
	}
	e := &ONNX{cfg: cfg, tk: tk, output: outs[0].Name, padID: 0}
	if id, ok := tk.TokenToId("<pad>"); ok {
		e.padID = int64(id)
	} else if id, ok := tk.TokenToId("[PAD]"); ok {
		e.padID = int64(id)
	}
	for _, in := range ins {
		switch in.Name {
		case "input_ids", "attention_mask", "token_type_ids":
			e.inputs = append(e.inputs, in.Name)
		default:
			return nil, fmt.Errorf("embed: model has unknown input %q", in.Name)
		}
	}
	opts, err := ort.NewSessionOptions()
	if err != nil {
		return nil, fmt.Errorf("embed: %w", err)
	}
	defer func() { _ = opts.Destroy() }()
	if cfg.Threads > 0 {
		if err := opts.SetIntraOpNumThreads(cfg.Threads); err != nil {
			return nil, fmt.Errorf("embed: %w", err)
		}
	}
	e.sess, err = ort.NewDynamicAdvancedSession(cfg.ModelPath, e.inputs, []string{e.output}, opts)
	if err != nil {
		return nil, fmt.Errorf("embed: open model: %w", err)
	}
	return e, nil
}

// Embed implements Embedder. Canceling ctx stops the run in progress.
func (e *ONNX) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.sess == nil {
		return nil, errors.New("embed: embedder is closed")
	}
	out := make([][]float32, 0, len(texts))
	for i := range texts {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		vecs, err := e.run(ctx, texts[i:i+1])
		if err != nil {
			return nil, err
		}
		out = append(out, vecs...)
	}
	return out, nil
}

func (e *ONNX) run(ctx context.Context, texts []string) ([][]float32, error) {
	tokens := make([][]int, len(texts))
	for i, t := range texts {
		enc, err := e.tk.EncodeSingle(e.cfg.Prefix+cleanText(t), true)
		if err != nil {
			return nil, fmt.Errorf("embed: tokenize: %w", err)
		}
		tokens[i] = truncate(enc.GetIds(), e.cfg.MaxTokens)
	}
	b := newBatch(tokens, e.padID)
	shape := ort.NewShape(int64(b.rows), int64(b.cols))
	inputs := make([]ort.Value, 0, len(e.inputs))
	defer func() {
		for _, v := range inputs {
			_ = v.Destroy()
		}
	}()
	for _, name := range e.inputs {
		data := b.ids
		switch name {
		case "attention_mask":
			data = b.mask
		case "token_type_ids":
			data = make([]int64, len(b.ids))
		}
		t, err := ort.NewTensor(shape, data)
		if err != nil {
			return nil, fmt.Errorf("embed: %w", err)
		}
		inputs = append(inputs, t)
	}

	ro, err := ort.NewRunOptions()
	if err != nil {
		return nil, fmt.Errorf("embed: %w", err)
	}
	defer func() { _ = ro.Destroy() }()
	stop := context.AfterFunc(ctx, func() { _ = ro.Terminate() })
	defer stop()

	outputs := []ort.Value{nil}
	if err := e.sess.RunWithOptions(inputs, outputs, ro); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("embed: run model: %w", err)
	}
	defer func() { _ = outputs[0].Destroy() }()
	hidden, ok := outputs[0].(*ort.Tensor[float32])
	if !ok {
		return nil, fmt.Errorf("embed: output %q is not a float32 tensor", e.output)
	}
	s := hidden.GetShape()
	if len(s) != 3 || s[0] != int64(b.rows) || s[1] != int64(b.cols) {
		return nil, fmt.Errorf("embed: output %q has shape %v, want [%d %d dim]", e.output, s, b.rows, b.cols)
	}
	return meanPool(hidden.GetData(), b, int(s[2])), nil
}

// Close frees the model. The runtime is unloaded when the last ONNX closes.
func (e *ONNX) Close() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.sess == nil {
		return nil
	}
	err := e.sess.Destroy()
	e.sess = nil
	releaseRuntime()
	return err
}

// ONNX Runtime has one process-wide environment, bound to one library file.
var env struct {
	sync.Mutex
	users int
	path  string
}

func acquireRuntime(path string) error {
	env.Lock()
	defer env.Unlock()
	if env.users > 0 {
		if path != env.path {
			return fmt.Errorf("embed: ONNX Runtime already loaded from %s", env.path)
		}
		env.users++
		return nil
	}
	ort.SetSharedLibraryPath(path)
	if err := ort.InitializeEnvironment(); err != nil {
		return fmt.Errorf("embed: load ONNX Runtime: %w", err)
	}
	env.users, env.path = 1, path
	return nil
}

func releaseRuntime() {
	env.Lock()
	defer env.Unlock()
	env.users--
	if env.users == 0 {
		_ = ort.DestroyEnvironment()
	}
}
