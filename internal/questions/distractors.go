package questions

import (
	"maps"
	"regexp"
	"slices"
	"strings"
)

// DistractorRule says how close the wrong options of a multiple-choice
// Question must be to the right one at tier t. They get closer as the
// Claim's Knowledge Level rises: plausible at the definition tier, near
// misses that differ in one key detail above it.
func DistractorRule(t Tier) string {
	switch t {
	case TierMechanism:
		return "near misses of the right option: the same category, unit and wording, each differing from it in one key detail (a step, a cause, a condition or a value)."
	case TierApplication:
		return "the closest near misses: the same category, unit and wording as the right option, each differing from it in exactly one key detail, a common misconception where there is one. For example \"1000 GB\" against \"1024 GB\"."
	default:
		return "plausible answers of the same category and unit as the right one: other things of the same kind, or other values in the same unit, that only knowing the fact rules out."
	}
}

// unitKeys maps the unit words a quantity can carry, lowercased, to a key
// per spelling: plural and case fold together, but a symbol ("GB") and the
// word it abbreviates ("gigabytes") stay apart, since they look different
// on screen. Only these words count, so "3 casos" is no unit.
var unitKeys = func() map[string]string {
	m := map[string]string{}
	add := func(key string, spellings ...string) {
		for _, s := range append(spellings, key) {
			m[s] = key
		}
	}
	for _, sym := range []string{"kb", "mb", "gb", "tb", "pb", "kib", "mib", "gib", "tib", "kbps", "mbps", "gbps", "ns", "µs", "us", "ms", "s", "min", "h", "hz", "khz", "mhz", "ghz", "%"} {
		add(sym)
	}
	add("bit", "bits")
	add("byte", "bytes")
	for _, p := range []string{"kilo", "mega", "giga", "tera", "peta", "kibi", "mebi", "gibi", "tebi"} {
		add(p+"byte", p+"bytes")
		add(p+"bit", p+"bits")
	}
	add("nanosegundo", "nanosegundos", "nanosecond", "nanoseconds")
	add("microssegundo", "microssegundos", "microsecond", "microseconds")
	add("milissegundo", "milissegundos", "millisecond", "milliseconds")
	add("segundo", "segundos", "second", "seconds")
	add("minuto", "minutos", "minute", "minutes")
	add("hora", "horas", "hour", "hours")
	add("dia", "dias", "day", "days")
	add("hertz")
	add("porcento", "percent")
	return m
}()

// quantity is a number followed by a word or "%".
var quantity = regexp.MustCompile(`\d(?:[\d.,]*\d)?\s*([\p{L}µ]+|%)`)

func units(option string) []string {
	set := map[string]bool{}
	for _, m := range quantity.FindAllStringSubmatch(option, -1) {
		if key, ok := unitKeys[strings.ToLower(m[1])]; ok {
			set[key] = true
		}
	}
	return slices.Sorted(maps.Keys(set))
}

// SurfaceGiveaway reports whether the options of a multiple-choice Question
// differ in their units: when any option states a quantity in a known unit,
// every option must state its quantities in the same units, spelled the
// same way. "1000 Megabytes" against "1024 Gigabytes" fails; "1000 GB"
// against "1024 GB" passes. An option that differs this way can be told
// apart by its surface, without knowing the fact.
//
// The check is narrow on purpose: a fixed list of units, compared as
// written, is reliable. Other surface features (length, register, an
// option of another kind) need judgement, and are left to the prompt and
// to Question Feedback.
func SurfaceGiveaway(options []string) bool {
	for i := 1; i < len(options); i++ {
		if !slices.Equal(units(options[i]), units(options[0])) {
			return true
		}
	}
	return false
}
