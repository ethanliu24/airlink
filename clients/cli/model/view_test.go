package model

import (
	"slices"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
)

func TestComposeLayoutFitsTerminal(t *testing.T) {
	for _, size := range [][2]int{{80, 24}, {81, 25}, {120, 40}, {160, 60}} {
		m := Model{width: size[0], height: size[1]}
		width, height := lipgloss.Size(m.composeLayout())
		if width != m.width || height != m.height {
			t.Errorf("terminal %dx%d: rendered %dx%d", m.width, m.height, width, height)
		}
	}
}

func TestComposeLayoutSmallTerminal(t *testing.T) {
	for _, size := range [][2]int{{79, 24}, {80, 23}, {40, 10}, {1, 1}} {
		m := Model{width: size[0], height: size[1]}
		layout := m.composeLayout()
		width, height := lipgloss.Size(layout)
		if width > m.width || height > m.height {
			t.Errorf("terminal %dx%d: fallback rendered %dx%d", m.width, m.height, width, height)
		}
		if m.width >= 40 && !strings.Contains(layout, "Terminal too small") {
			t.Errorf("terminal %dx%d: missing resize message", m.width, m.height)
		}
	}
}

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
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := split(tc.total, tc.sizes...)
			if !slices.Equal(got, tc.want) {
				t.Errorf("split = %v, want %v", got, tc.want)
			}
		})
	}
}
