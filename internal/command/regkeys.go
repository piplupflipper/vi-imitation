package command

import (
	"strings"
	"unicode/utf8"

	"github.com/piplupflipper/vi-imitation/internal/editcmd"
)

// レジスターのテキストの中で特殊キーを表す内部の列（FR-350）。
//
// Vim 9.1 と同じく、特殊キーを、バイト 0x80（Vim の K_SPECIAL）で始まる 3 バイトの列で持つ。
// 0x80 は UTF-8 の続きのバイトで、文字の先頭に来ることが無いので、正しい UTF-8 の本文（打った文字、貼った文字）とはぶつからない。
// 列を "ap で貼るとバッファには不正な UTF-8 のバイトとして入り、画面には Vim と同じく <80>kD の形で出る（internal/ui の nextGlyph）。
//
//	0x80 'k' 'D'      修飾キーの無い特殊キー。2 バイトは Vim の termcap の名前（<Del> は kD、<Up> は ku。vimCodes）
//	0x80 0xfd n       修飾キーの無いマウスの出来事。n は Vim の KE_ の値（<LeftMouse> は 0x2c。vimExtra）
//	0x80 0xfc m キー  修飾キーの付いたキー。m は Vim の MOD_MASK_ のビット（vimModShift など）で、後ろに修飾キーを除いたキーを 1 つ続ける
//
// 0x80 の 2 バイト目の 0xfc と 0xfd は UTF-8 に現れないバイトなので、列の後ろの文字と組んで正しい UTF-8 になることも無い。
// 修飾キーの付いたキーは、Vim のように種類ごとの短い形（<C-Left> の 0x80 0xfd 'U'、<S-Tab> の kB など）に変えず、いつも 0xfc の形で書く。
// Vim はどちらの形も同じキーとして再生する（2026-12-02 に Vim 9.1 で 0x80 0xfc 0x04 0x80 'k' 'l' が <C-Left> として働くことを確かめた）。
const (
	vimSpecial  = 0x80 // K_SPECIAL
	vimModifier = 0xfc // KS_MODIFIER
	vimExtra    = 0xfd // KS_EXTRA
)

// Vim の MOD_MASK_ のビット（修飾キーの列の m）。
const (
	vimModShift  = 0x02
	vimModCtrl   = 0x04
	vimModAlt    = 0x08
	vimModMeta   = 0x10 // 読むときは Alt と同じに扱う（Vim の <M-> と <A-> は同じキー）
	vimModClicks = 0x60 // 2〜4 回目のクリック（0x20、0x40、0x60）
	// modVerbatimBit は、Vim の使わないビットで、editcmd.ModVerbatim（スニペットの挿入と移動の記録。FR-494）を表す。本体だけの形である。
	modVerbatimBit = 0x01
)

// vimClicks は、クリックの回数（Key.Clicks の 1〜4）を、修飾キーの列の m のビットにする表である。1 回目は 0 である。
var vimClicks = [5]byte{0, 0, 0x20, 0x40, 0x60}

// rawControl は、修飾キーの無いときに制御文字 1 バイトで書く特殊キーである（今までと同じ形）。
var rawControl = map[editcmd.Code]byte{
	editcmd.CodeEsc:       0x1b,
	editcmd.CodeEnter:     '\r',
	editcmd.CodeTab:       '\t',
	editcmd.CodeBackspace: 0x08,
}

// vimCodes は、修飾キーの無い特殊キーの、0x80 に続く 2 バイトである（Vim 9.1 の "\<Del>" などのバイト列。2026-12-02 に確かめた）。
// F キーは init で足す。
var vimCodes = map[editcmd.Code]string{
	editcmd.CodeDelete:   "kD",
	editcmd.CodeUp:       "ku",
	editcmd.CodeDown:     "kd",
	editcmd.CodeLeft:     "kl",
	editcmd.CodeRight:    "kr",
	editcmd.CodeHome:     "kh",
	editcmd.CodeEnd:      "@7",
	editcmd.CodePageUp:   "kP",
	editcmd.CodePageDown: "kN",
	editcmd.CodeInsert:   "kI",
	// <BS> は修飾キーが付いたときだけこの形で書く（修飾キーの無い <BS> は 0x08。rawText）。
	editcmd.CodeBackspace: "kb",
}

// vimMouse は、マウスの出来事の、0x80 0xfd に続く 1 バイト（Vim の KE_LEFTMOUSE など）である。
var vimMouse = map[editcmd.Code]byte{
	editcmd.CodeLeftMouse:        0x2c,
	editcmd.CodeLeftDrag:         0x2d,
	editcmd.CodeLeftRelease:      0x2e,
	editcmd.CodeMiddleMouse:      0x2f,
	editcmd.CodeMiddleDrag:       0x30,
	editcmd.CodeMiddleRelease:    0x31,
	editcmd.CodeRightMouse:       0x32,
	editcmd.CodeRightDrag:        0x33,
	editcmd.CodeRightRelease:     0x34,
	editcmd.CodeScrollWheelUp:    0x4b,
	editcmd.CodeScrollWheelDown:  0x4c,
	editcmd.CodeScrollWheelLeft:  0x4e,
	editcmd.CodeScrollWheelRight: 0x4d,
}

// vimCodeKeys と vimMouseKeys は、vimCodes と vimMouse の逆引きである。
var (
	vimCodeKeys  = map[string]editcmd.Code{}
	vimMouseKeys = map[byte]editcmd.Code{}
)

func init() {
	// F1〜F9 は k1〜k9、F10 は k;、F11〜F19 は F1〜F9、F20 は FA（Vim の termcap の名前）。
	for n := 1; n <= editcmd.MaxFunctionKey; n++ {
		c, _ := editcmd.FunctionKey(n)
		switch {
		case n <= 9:
			vimCodes[c] = "k" + string(rune('0'+n))
		case n == 10:
			vimCodes[c] = "k;"
		case n <= 19:
			vimCodes[c] = "F" + string(rune('0'+n-10))
		default:
			vimCodes[c] = "F" + string(rune('A'+n-20))
		}
	}
	for c, s := range vimCodes {
		vimCodeKeys[s] = c
	}
	for c, b := range vimMouse {
		vimMouseKeys[b] = c
	}
}

// rawText は、マクロとして記録したキーの列を、Vim のレジスターと同じテキストにする（FR-350）。
//
//   - 修飾キーの無い文字は、その文字の UTF-8
//   - <Esc> は "\x1b"、<CR> は "\r"、<Tab> は "\t"、<BS> は "\x08"、Ctrl だけが付いた英字（<C-a>〜<C-z>）は制御文字
//   - それ以外の特殊キーと、修飾キーの付いたキーは、0x80 で始まる内部の列（このファイルの冒頭の表）
//
// 内部の列にできないキー（種類の値が表に無いもの）は、Vim の表記（<Code99> など）で書く。表に無い種類は作らない（テストで確かめる）。
//
// req: FR-350
func rawText(keys []editcmd.Key) string {
	var sb strings.Builder
	for _, k := range keys {
		writeRawKey(&sb, k)
	}
	return sb.String()
}

// writeRawKey は、キー k を rawText の形で sb に書く。
func writeRawKey(sb *strings.Builder, k editcmd.Key) {
	if k.Mod == 0 {
		writeRawBase(sb, k)
		return
	}
	if k.Code == editcmd.CodeRune && k.Mod == editcmd.ModCtrl && k.Rune >= 'a' && k.Rune <= 'z' {
		sb.WriteRune(k.Rune - 'a' + 1)
		return
	}
	var m byte
	if k.Mod&editcmd.ModShift != 0 {
		m |= vimModShift
	}
	if k.Mod&editcmd.ModCtrl != 0 {
		m |= vimModCtrl
	}
	if k.Mod&editcmd.ModAlt != 0 {
		m |= vimModAlt
	}
	if k.Mod&editcmd.ModVerbatim != 0 {
		m |= modVerbatimBit
	}
	if k.IsMousePress() {
		m |= vimClicks[k.Clicks()]
	}
	base := editcmd.Key{Code: k.Code, Rune: k.Rune}
	if m == 0 || !rawEncodable(base) {
		sb.WriteString(k.String())
		return
	}
	sb.WriteByte(vimSpecial)
	sb.WriteByte(vimModifier)
	sb.WriteByte(m)
	if base.Code == editcmd.CodeBackspace {
		// 修飾キーの付いた <BS> は Vim と同じく kb で書く（0x08 だと <C-h> と読める）。
		sb.WriteString("\x80kb")
		return
	}
	writeRawBase(sb, base)
}

// rawEncodable は、修飾キーの無いキー k を、rawText の形で書けるかを返す。
func rawEncodable(k editcmd.Key) bool {
	if _, ok := rawControl[k.Code]; ok || k.Code == editcmd.CodeRune {
		return true
	}
	if _, ok := vimCodes[k.Code]; ok {
		return true
	}
	_, ok := vimMouse[k.Code]
	return ok
}

// writeRawBase は、修飾キーの無いキー k を rawText の形で sb に書く。
func writeRawBase(sb *strings.Builder, k editcmd.Key) {
	if k.Code == editcmd.CodeRune {
		sb.WriteRune(k.Rune)
		return
	}
	if b, ok := rawControl[k.Code]; ok {
		sb.WriteByte(b)
		return
	}
	if s, ok := vimCodes[k.Code]; ok {
		sb.WriteByte(vimSpecial)
		sb.WriteString(s)
		return
	}
	if b, ok := vimMouse[k.Code]; ok {
		sb.WriteByte(vimSpecial)
		sb.WriteByte(vimExtra)
		sb.WriteByte(b)
		return
	}
	sb.WriteString(k.String())
}

// keysFromText は、レジスターのテキストをキーの列にする（rawText の逆。FR-350）。
//
// 0x80 で始まる内部の列は、その特殊キーとして読む。本文に書かれた <Del> のような表記は、Vim と同じく 5 文字の文字として読む。
// "\n" は <CR> として読む（行単位のレジスターを @ で再生するとき、行の区切りは <CR> に当たる）。"\x7f" も <BS> として読む。
// 内部の列として読めない 0x80 と、ほかの不正な UTF-8 のバイトは、今までと同じく 1 バイトを U+FFFD の文字として読む。
//
// req: FR-350
func keysFromText(text string) []editcmd.Key {
	r := rawKeyReader{text: text}
	return r.all()
}

// rawKeyReader は、keysFromText の読み手である。
type rawKeyReader struct {
	text string
	// reads は、keyAt を呼んだ回数である。時間が長さに比例することを、テストが回数で確かめるのに使う（#1116）。
	reads int
}

// all は、text の全体をキーの列にする。
// 1 つのキーを読むのに見るバイトは、修飾キーの列（3 バイト）と、その後の 1 つのキー（4 バイトまで）までなので、
// 時間はテキストの長さに比例する。
func (r *rawKeyReader) all() []editcmd.Key {
	keys := make([]editcmd.Key, 0, len(r.text))
	for i := 0; i < len(r.text); {
		k, n := r.keyAt(i, true)
		keys = append(keys, k)
		i += n
	}
	return keys
}

// keyAt は、text の i バイト目から始まるキーを 1 つ読み、読んだバイト数を返す。modifier が偽なら、修飾キーの列（0x80 0xfc）を読まない。
// 修飾キーの列の後のキーは modifier を偽にして読み、修飾キーの列を重ねない（Vim も重ねた列を作らない）。
// 重ねると、読めなかったときに 1 バイト進んで同じ列を読み直すので、0x80 0xfc の繰り返しで時間が長さの 2 乗を超えて延びる
// （PR #508 のレビューの必須 2）。重ねた列の外側は、内部の列として読めない 0x80 として扱う。
func (r *rawKeyReader) keyAt(i int, modifier bool) (editcmd.Key, int) {
	r.reads++
	text := r.text
	if text[i] == vimSpecial {
		if k, n, ok := r.specialKeyAt(i, modifier); ok {
			return k, n
		}
		return editcmd.Rune(utf8.RuneError), 1
	}
	c, n := utf8.DecodeRuneInString(text[i:])
	switch {
	case c == 0x1b:
		return editcmd.Special(editcmd.CodeEsc), n
	case c == '\r' || c == '\n':
		return editcmd.Special(editcmd.CodeEnter), n
	case c == '\t':
		return editcmd.Special(editcmd.CodeTab), n
	case c == 0x08 || c == 0x7f:
		return editcmd.Special(editcmd.CodeBackspace), n
	case c >= 1 && c <= 26:
		return editcmd.Key{Code: editcmd.CodeRune, Rune: 'a' + c - 1, Mod: editcmd.ModCtrl}.Normalize(), n
	}
	return editcmd.Rune(c), n
}

// specialKeyAt は、text の i バイト目（0x80）から始まる内部の列を 1 つのキーとして読む。読めなければ ok は false である。
// modifier が偽なら、修飾キーの列は読めない列とする（keyAt）。
func (r *rawKeyReader) specialKeyAt(i int, modifier bool) (k editcmd.Key, n int, ok bool) {
	text := r.text
	if i+2 >= len(text) {
		return editcmd.Key{}, 0, false
	}
	switch text[i+1] {
	case vimModifier:
		if !modifier || i+3 >= len(text) {
			return editcmd.Key{}, 0, false // 修飾キーの列が重なったか、修飾キーの後にキーが無い
		}
		base, bn := r.keyAt(i+3, false)
		if base.Code == editcmd.CodeRune && base.Rune == utf8.RuneError && bn == 1 {
			return editcmd.Key{}, 0, false // 修飾キーの後が読めないバイト
		}
		m := text[i+2]
		if m&vimModShift != 0 {
			base.Mod |= editcmd.ModShift
		}
		if m&vimModCtrl != 0 {
			base.Mod |= editcmd.ModCtrl
		}
		if m&(vimModAlt|vimModMeta) != 0 {
			base.Mod |= editcmd.ModAlt
		}
		if m == modVerbatimBit && editcmd.CanVerbatim(base.Code) {
			base = editcmd.Verbatim(base.Code)
		}
		if c := int(m&vimModClicks) >> 5; c > 0 && base.IsMousePress() {
			base = base.WithClicks(c + 1)
		}
		return base.Normalize(), 3 + bn, true
	case vimExtra:
		if c, ok := vimMouseKeys[text[i+2]]; ok {
			return editcmd.Special(c), 3, true
		}
		return editcmd.Key{}, 0, false
	}
	if c, ok := vimCodeKeys[text[i+1:i+3]]; ok {
		return editcmd.Special(c), 3, true
	}
	return editcmd.Key{}, 0, false
}
