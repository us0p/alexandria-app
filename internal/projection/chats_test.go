package projection_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/us0p/alexandria-app/internal/cache"
	"github.com/us0p/alexandria-app/internal/chat"
	"github.com/us0p/alexandria-app/internal/doubt"
	"github.com/us0p/alexandria-app/internal/eventlog"
	"github.com/us0p/alexandria-app/internal/projection"
)

// chatTables are the tables projection.Chats creates.
var chatTables = []string{"chat_messages"}

func TestChatThreadAppendsInOrderPerThread(t *testing.T) {
	h := newReviewHarness(t)
	ctx := t.Context()
	th, other := chat.ThreadOfQuestion("q1"), chat.ThreadOfQuestion("q2")

	if n, err := projection.ChatCount(ctx, h.db(), th); err != nil || n != 0 {
		t.Fatalf("empty thread: %d, %v", n, err)
	}
	m1 := put(h, chat.AppendedKind, chat.Appended{Thread: th, Role: chat.User, Text: "  Por que?  "})
	m2 := put(h, chat.AppendedKind, chat.Appended{
		Thread: th, Role: chat.Assistant, Text: "Porque sim.", Searched: true, Model: "m",
		Sources: []chat.Source{{Title: "A", URL: "https://a"}},
	})
	put(h, chat.AppendedKind, chat.Appended{Thread: other, Role: chat.User, Text: "outra"})
	m3 := put(h, chat.AppendedKind, chat.Appended{Thread: th, Role: chat.User, Text: "E então?"})

	got, err := projection.ChatMessages(ctx, h.db(), th)
	if err != nil || len(got) != 3 {
		t.Fatalf("thread = %+v, %v", got, err)
	}
	if got[0].ID != m1 || got[1].ID != m2 || got[2].ID != m3 {
		t.Errorf("order = %s %s %s, want %s %s %s", got[0].ID, got[1].ID, got[2].ID, m1, m2, m3)
	}
	if got[0].Role != chat.User || got[0].Text != "Por que?" || got[0].Searched || len(got[0].Sources) != 0 || got[0].AtNS == 0 {
		t.Errorf("first = %+v", got[0])
	}
	if a := got[1]; a.Role != chat.Assistant || !a.Searched || a.Model != "m" || len(a.Sources) != 1 || a.Sources[0].URL != "https://a" || a.Sources[0].Title != "A" {
		t.Errorf("answer = %+v", a)
	}
	if n, _ := projection.ChatCount(ctx, h.db(), th); n != 3 {
		t.Errorf("count = %d", n)
	}
	if n, _ := projection.ChatCount(ctx, h.db(), other); n != 1 {
		t.Errorf("other count = %d", n)
	}
	h.checkRebuild("chat")
}

func TestChatMessagesMissingPartsAreSkipped(t *testing.T) {
	h := newReviewHarness(t)
	th := chat.ThreadOfDoubt("d")
	put(h, chat.AppendedKind, chat.Appended{Thread: th, Role: chat.User, Text: "ok"})
	put(h, chat.AppendedKind, chat.Appended{Thread: th, Role: chat.User, Text: " \n "})
	put(h, chat.AppendedKind, chat.Appended{Thread: th, Role: "robot", Text: "x"})
	put(h, chat.AppendedKind, chat.Appended{Role: chat.User, Text: "no thread"})
	got, err := projection.ChatMessages(t.Context(), h.db(), th)
	if err != nil || len(got) != 1 || got[0].Text != "ok" {
		t.Errorf("thread = %+v, %v", got, err)
	}
	h.checkRebuild("malformed chat events")
}

func openChatCache(t *testing.T, lib string, log *eventlog.Log) *cache.Cache {
	t.Helper()
	c, _, err := cache.Open(t.Context(), cache.Config{
		BaseDir: t.TempDir(), Library: lib, LibraryID: log.LibraryID(), Source: log,
		Projectors: []cache.Projector{projection.Notes{}, projection.Doubts{}, projection.Chats{}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func threadText(t *testing.T, c *cache.Cache, thread string) string {
	t.Helper()
	ms, err := projection.ChatMessages(t.Context(), c.DB(), thread)
	if err != nil {
		t.Fatal(err)
	}
	var out string
	for _, m := range ms {
		out += fmt.Sprintf("%s:%s ", m.Role, m.Text)
	}
	return out
}

// Two devices write to the same Question's thread while offline; after the
// logs meet, both read the thread in time order, and a Doubt saved from it
// on one device is found by its thread on the other.
func TestChatThreadConvergesAcrossDevices(t *testing.T) {
	lib := t.TempDir()
	th := chat.ThreadOfQuestion("q1")
	writeDevice(t, lib, doubtDeviceX,
		doubtEvent(t, chat.AppendedKind, doubtDeviceX, 1, "2026-12-01T10:00:00Z", chat.Appended{Thread: th, Role: chat.User, Text: "um"}),
		doubtEvent(t, chat.AppendedKind, doubtDeviceX, 2, "2026-12-01T10:00:05Z", chat.Appended{Thread: th, Role: chat.Assistant, Text: "dois"}),
		doubtEvent(t, chat.AppendedKind, doubtDeviceX, 3, "2026-12-01T12:00:00Z", chat.Appended{Thread: th, Role: chat.User, Text: "quatro"}),
	)
	saved := doubtEvent(t, doubt.CreatedKind, doubtDeviceY, 2, "2026-12-01T11:30:00Z", doubt.Created{Text: "um", QuestionID: "q1", Thread: th})
	writeDevice(t, lib, doubtDeviceY,
		doubtEvent(t, chat.AppendedKind, doubtDeviceY, 1, "2026-12-01T11:00:00Z", chat.Appended{Thread: th, Role: chat.User, Text: "tres"}),
		saved,
	)
	log, err := eventlog.Open(eventlog.Config{Library: lib, ConfigDir: t.TempDir(), Clock: &stepClock{t: time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = log.Close() })
	c := openChatCache(t, lib, log)
	if _, err := c.CatchUp(t.Context()); err != nil {
		t.Fatal(err)
	}
	want := "user:um assistant:dois user:tres user:quatro "
	if got := threadText(t, c, th); got != want {
		t.Errorf("thread = %q, want %q", got, want)
	}

	// A message appended here, then a fresh cache over the same log (a
	// device syncing it, or a rebuild) reads the same thread.
	d, _ := chat.AppendedKind.Draft(chat.Appended{Thread: th, Role: chat.Assistant, Text: "cinco"})
	if _, err := log.Append(d); err != nil {
		t.Fatal(err)
	}
	if _, err := c.CatchUp(t.Context()); err != nil {
		t.Fatal(err)
	}
	fresh := openChatCache(t, lib, log)
	if _, err := fresh.CatchUp(t.Context()); err != nil {
		t.Fatal(err)
	}
	want += "assistant:cinco "
	if a, b := threadText(t, c, th), threadText(t, fresh, th); a != want || b != want {
		t.Errorf("incremental %q, rebuilt %q, want %q", a, b, want)
	}

	// The Doubt saved from the thread is found by it, on both caches.
	for _, cc := range []*cache.Cache{c, fresh} {
		d, ok, err := projection.DoubtByThread(t.Context(), cc.DB(), th)
		if err != nil || !ok || d.ID != saved.ID || d.Thread != th || d.QuestionID != "q1" {
			t.Errorf("doubt by thread = %+v, %v, %v", d, ok, err)
		}
		if _, ok, _ := projection.DoubtByThread(t.Context(), cc.DB(), "question:none"); ok {
			t.Error("found a Doubt for a thread nobody saved")
		}
		if _, ok, _ := projection.DoubtByThread(t.Context(), cc.DB(), ""); ok {
			t.Error("the empty thread matched the Doubts that have none")
		}
	}
}
