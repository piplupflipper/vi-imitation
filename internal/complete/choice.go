package complete

// Choice は、候補の列と、選んでいる候補である（Neovim の expand_T の xp_files、xp_orig、xp_selected）。
// コマンドラインの補完（internal/editor の cmdcomplete.go）と、1 行の補完（State）が同じ選び方を使う。
// 選び方は Neovim 0.12.5 の get_next_or_prev_match と同じで、最後の候補の次と最初の候補の前は、補い始めたときの語（Orig）に戻る。
type Choice struct {
	// Items は、候補を入れる形で並べたものである。Shown は、一覧に出す形である。
	Items, Shown []string
	// Orig は、補い始めたときの語である。
	Orig string
	// Selected は、入れている候補の添字である。-1 なら Orig を入れている。
	Selected int
}

// Text は、i 番目の候補（-1 なら補い始めたときの語）を返す。
func (c *Choice) Text(i int) string {
	if i < 0 {
		return c.Orig
	}
	return c.Items[i]
}

// Step は、選んでいる候補から delta が正なら次へ、負なら前へ動いた先の添字を返す（-1 は補い始めたときの語）。
// 補い始めたときの語の前は、最後の候補である。
//
// req: FR-198
func (c *Choice) Step(delta int) int {
	n := len(c.Items)
	i := c.Selected
	if delta < 0 {
		if i == -1 {
			i = n
		}
		i--
	} else {
		i++
	}
	if i < 0 || i >= n {
		return -1
	}
	return i
}

// Page は、一覧の高さ height（2 行を残す）だけ先（down なら）か前へ動いた先の添字を返す（Neovim の WILD_PAGEDOWN と WILD_PAGEUP）。
// 最後の候補で先へ、最初の候補で前へ送ると補い始めたときの語に戻り、その語からは最初か最後の候補へ移る。
//
// req: FR-198
func (c *Choice) Page(down bool, height int) int {
	n := len(c.Items)
	if height > 3 {
		height -= 2
	}
	height = max(height, 1)
	i := c.Selected
	switch {
	case down && i == n-1, !down && i == 0:
		return -1
	case down && i < 0:
		return 0
	case !down && i < 0:
		return n - 1
	case down:
		return min(i+height, n-1)
	}
	return max(i-height, 0)
}
