package views

import (
	"slices"
	"testing"
)

func TestSplit(t *testing.T) {
	for _, tc := range []struct {
		name  string
		total int
		sizes []splitSize
		want  []int
	}{
		{"percentages", 81, []splitSize{{weight: 0.75}, {weight: 0.25}}, []int{60, 21}},
		{"fixed and weighted", 100, []splitSize{{weight: 0.25}, {fixed: 20}, {weight: 0.75}}, []int{20, 20, 60}},
		{"minimum", 24, []splitSize{{weight: 0.18, min: 6}, {weight: 0.82}, {fixed: 4}}, []int{6, 14, 4}},
		{"odd total", 101, []splitSize{{weight: 0.1}, {weight: 0.2}, {weight: 0.7}}, []int{10, 20, 71}},
		{"fixed only", 10, []splitSize{{fixed: 4}, {fixed: 6}}, []int{4, 6}},
		{"fixed exceeds total", 5, []splitSize{{fixed: 7}, {weight: 1}}, []int{5, 0}},
		{"later minimum", 10, []splitSize{{weight: 0.9}, {weight: 0.1, min: 4}}, []int{6, 4}},
		{"zero weight", 10, []splitSize{{weight: 0.5}, {}, {weight: 0.5}}, []int{5, 0, 5}},
		{"empty total", 0, []splitSize{{fixed: 4}, {weight: 1, min: 2}}, []int{0, 0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := split(tc.total, tc.sizes...)
			if !slices.Equal(got, tc.want) {
				t.Errorf("split = %v, want %v", got, tc.want)
			}
		})
	}
}
