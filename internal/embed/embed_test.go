package embed

import (
	"math"
	"testing"
)

func TestCosine(t *testing.T) {
	tests := []struct {
		name string
		a, b []float32
		want float32
	}{
		{"identical", []float32{1, 2, 3}, []float32{1, 2, 3}, 1},
		{"scale does not matter", []float32{1, 2, 3}, []float32{2, 4, 6}, 1},
		{"opposite", []float32{1, -1}, []float32{-1, 1}, -1},
		{"orthogonal", []float32{1, 0}, []float32{0, 1}, 0},
		{"45 degrees", []float32{1, 0}, []float32{1, 1}, float32(1 / math.Sqrt2)},
		{"zero vector", []float32{0, 0}, []float32{1, 1}, 0},
		{"both zero", []float32{0, 0}, []float32{0, 0}, 0},
		{"empty", nil, nil, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Cosine(tt.a, tt.b)
			if math.Abs(float64(got-tt.want)) > 1e-6 {
				t.Errorf("Cosine(%v, %v) = %v, want %v", tt.a, tt.b, got, tt.want)
			}
			if back := Cosine(tt.b, tt.a); back != got {
				t.Errorf("Cosine is not symmetric: %v vs %v", got, back)
			}
		})
	}
}

func TestCosineStaysInRange(t *testing.T) {
	// Values whose float rounding would push the result past 1.
	v := []float32{0.1, 0.2, 0.3, 0.4, 0.5, 0.6, 0.7}
	if got := Cosine(v, v); got > 1 || got < 0.999999 {
		t.Errorf("Cosine(v, v) = %v, want 1", got)
	}
}

func TestCosinePanicsOnDimensionMismatch(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("Cosine of different dimensions did not panic")
		}
	}()
	Cosine([]float32{1, 2}, []float32{1, 2, 3})
}

func TestNormalize(t *testing.T) {
	tests := []struct {
		name string
		in   []float32
		want []float32
	}{
		{"3-4-5", []float32{3, 4}, []float32{0.6, 0.8}},
		{"already unit", []float32{0, 1}, []float32{0, 1}},
		{"negative", []float32{-2, 0}, []float32{-1, 0}},
		{"zero stays zero", []float32{0, 0}, []float32{0, 0}},
		{"empty", []float32{}, []float32{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := append([]float32(nil), tt.in...)
			normalize(v)
			for i := range v {
				if math.Abs(float64(v[i]-tt.want[i])) > 1e-6 {
					t.Fatalf("normalize(%v) = %v, want %v", tt.in, v, tt.want)
				}
			}
		})
	}
}
