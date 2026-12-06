package challenge

import (
	"hash/fnv"
	"math/rand/v2"
)

// ShuffleOptions returns options in the order they are shown for one
// Question of a run, and where the right one (index correct of options)
// landed. The order depends only on the run's seed and the Question's id,
// so a reload shows the same order, and the stored Question is never
// changed. Answers must be checked against the returned order.
func ShuffleOptions(seed uint64, questionID string, options []string, correct int) (shuffled []string, newCorrect int) {
	h := fnv.New64a()
	_, _ = h.Write([]byte(questionID))
	rng := rand.New(rand.NewPCG(seed, h.Sum64())) //nolint:gosec // a shuffle, not a secret
	perm := rng.Perm(len(options))
	shuffled = make([]string, len(options))
	newCorrect = -1
	for i, from := range perm {
		shuffled[i] = options[from]
		if from == correct {
			newCorrect = i
		}
	}
	return shuffled, newCorrect
}
