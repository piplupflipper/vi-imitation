package ext

import "testing"

// pane/resize の params の検査（#736）。
func TestPaneResizeValidate(t *testing.T) {
	ok := []PaneResizeParams{
		{Panes: []PaneSize{{View: 1, Percent: 30}, {Buffer: 2}, {Buffer: 3}}},
		{Panes: []PaneSize{{Buffer: 2, Cells: 40}, {Buffer: 3}}},
		{Panes: []PaneSize{{View: 1, Percent: 60}, {View: 2, Percent: 40}}},
		{Panes: []PaneSize{{View: 1}, {Buffer: 1}}},
	}
	for _, p := range ok {
		if err := p.Validate(); err != nil {
			t.Errorf("Validate(%+v) = %v", p, err)
		}
	}
	bad := []PaneResizeParams{
		{},
		{Panes: []PaneSize{{View: 1}}},
		{Panes: []PaneSize{{View: 1}, {}}},
		{Panes: []PaneSize{{View: 1, Buffer: 2}, {Buffer: 3}}},
		{Panes: []PaneSize{{View: 1, Cells: -1}, {Buffer: 3}}},
		{Panes: []PaneSize{{View: 1, Percent: 101}, {Buffer: 3}}},
		{Panes: []PaneSize{{View: 1, Percent: -1}, {Buffer: 3}}},
		{Panes: []PaneSize{{View: 1, Percent: 10, Cells: 3}, {Buffer: 3}}},
		{Panes: []PaneSize{{View: 1, Percent: 60}, {Buffer: 3, Percent: 50}}},
		{Panes: []PaneSize{{View: 1}, {View: 1}}},
		{Panes: []PaneSize{{Buffer: 4}, {Buffer: 4}}},
	}
	for _, p := range bad {
		if err := p.Validate(); err == nil {
			t.Errorf("Validate(%+v) = nil, want 誤り", p)
		}
	}
}
