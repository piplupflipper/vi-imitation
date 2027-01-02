package command

import (
	"slices"

	"github.com/piplupflipper/vi-imitation/internal/editcmd"
)

// Recorder は、記録している途中のマクロである（FR-05）。キーを打つ利用者の画面 1 つに 1 つで、その画面でキーを受けうる全ての State が
// 同じものを指す（State.AttachRecorder）。このため、記録の途中でキーを受ける State が替わっても、記録は続く。
// qa:bn<CR>jq は、:bn の前後のキーをまとめて a に記録する（Vim 9.1 と同じ）。
//
// server では、編集の client に 1 つで、そのタブ、ポップアップ、ペインの部品が同じものを使う。別の client のキーは入らない。
// 記録を終えた列はレジスター（Shared）に入るので、ほかの client でも再生できる。終える前に Recorder を捨てれば、レジスターは変わらない。
//
// State と同じく、イベントループの goroutine 1 つだけが触る。ゼロ値は、記録していない Recorder である。
type Recorder struct {
	name rune          // 記録先のレジスター。0 なら記録していない
	keys []editcmd.Key // 記録を始めた後に受けたキー
}

// record は、記録中なら keys を足し、足したかを返す。
func (r *Recorder) record(keys ...editcmd.Key) bool {
	if r.name == 0 {
		return false
	}
	r.keys = append(r.keys, keys...)
	return true
}

// replaceLast は、最後に足したキーを keys に置き換える。キーが無ければ何もしない。
func (r *Recorder) replaceLast(keys []editcmd.Key) {
	if n := len(r.keys); n > 0 {
		r.keys = append(r.keys[:n-1], keys...)
	}
}

// dropTail は、記録中で、末尾が keys なら、それを取り除いて true を返す。そうでなければ何もせずに false を返す。
func (r *Recorder) dropTail(keys []editcmd.Key) bool {
	n := len(r.keys) - len(keys)
	if r.name == 0 || n < 0 || !slices.Equal(r.keys[n:], keys) {
		return false
	}
	r.keys = r.keys[:n]
	return true
}

// AttachRecorder は、この State が受けたキーの記録先を r にする。State を作った後と、State がキーを受ける画面が替わるとき
// （タブを別の client へ送るとき）に、次のキーを渡す前に呼ぶ。前の Recorder の記録は変えない。
//
// req: FR-05
func (s *State) AttachRecorder(r *Recorder) { s.rec = r }

// Recording は、この State の Recorder が記録しているレジスターを返す。記録していなければ 0 を返す。
// 同じ Recorder を指す State は、キーを受けていないものも同じ値を返す。
func (s *State) Recording() rune { return s.rec.name }

// keyParser は、記録中かを parser に知らせてから返す。記録は、同じ Recorder を指す別の State が始めるか終えることもあるので、
// キーを解釈させるたびに、これを通して知らせる。
func (s *State) keyParser() KeyParser {
	s.parser.SetRecording(s.Recording() != 0)
	return s.parser
}

// startRecording は、q{reg} である。以後 Feed に渡したキーを記録する（FR-05）。
func (s *State) startRecording(name rune) error {
	if s.Recording() != 0 {
		return failf("already recording")
	}
	if !recordable(name) {
		return failf("invalid register %q", name)
	}
	*s.rec = Recorder{name: name}
	return nil
}

// recordable は、マクロの記録先にできる名前であるかを返す。
func recordable(name rune) bool {
	return name >= 'a' && name <= 'z' || name >= 'A' && name <= 'Z'
}

// stopRecording は、記録中の q である。記録したキーの列（止めた q を除く）をレジスターに入れる。
// 大文字の名前は追記する。Vim と同じく、無名のレジスターは変えない。
//
// req: FR-05
func (s *State) stopRecording() {
	name, keys := s.rec.name, s.rec.keys
	if name == 0 {
		return
	}
	*s.rec = Recorder{}
	if n := len(keys); n > 0 {
		keys = keys[:n-1]
	}
	// qaq のように何も記録しなかった場合も、Vim と同じく空のテキストを書き込む（レジスターを空にする用途）。
	reg := Register{Text: rawText(keys), keys: append([]editcmd.Key{}, keys...), filled: true}
	if p := s.registers.slot(name); p != nil {
		if name >= 'A' && name <= 'Z' {
			reg = p.appendTo(reg)
		}
		*p = reg
	}
}
