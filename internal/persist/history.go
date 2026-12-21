package persist

import (
	"encoding/json"
	"fmt"
	"time"
	"unicode/utf8"
)

// HistoryItem は、state.json のうち、コマンドライン（:）と検索（/、?）の入力の履歴を持つ項目の名前である（FR-449）。
const HistoryItem = "history"

// HistoryFormat は、HistoryItem の項目の形式の版である。項目の中身の意味を変えたら 1 増やす
// （パッケージの doc の「state.json の項目と版」）。
const HistoryFormat = 1

// HistoryEntry は、入力の履歴の 1 件である（internal/command の HistoryEntry を、このパッケージの外に依らずに写したもの）。
type HistoryEntry struct {
	// Text は、入力した行の全体（先頭の :、/、? を除く）である。
	Text string
	// Delim は、検索の履歴で、入力を始めたキー（'/' か '?'）である。* と # が積んだパターンは 0 である。
	// コマンドラインの履歴では使わない（読むときは ':' にする）。
	Delim rune
	// Time は、その行を積んだ時刻である。複数の server の履歴を合わせるのに使う（MergeHistory）。
	Time time.Time
}

// Histories は、コマンドラインと検索の入力の履歴である。どちらも古い順に並べる（最後が最も新しい）。
type Histories struct {
	Cmd, Search []HistoryEntry
}

// HistoryItem の項目の中身は、コマンドラインと検索の 2 つの配列を持つオブジェクトで、どちらも古い順に並べる。
//
//	{
//	  "history": {
//	    "version": 1,
//	    "data": {
//	      "cmd": [{"text": "s/a/b/", "timeMs": 1797856114000}],
//	      "search": [{"text": "foo", "delim": "/", "timeMs": 1797856115000}]
//	    }
//	  }
//	}
//
// timeMs は積んだ時刻の Unix ミリ秒である。delim は検索の履歴だけに置き、"/" か "?" か、* と # が積んだ行では空である。
// text は JSON の文字列である。入力の行は文字（rune）の並びから作るので正しい UTF-8 で、正しくない UTF-8 を含む行
// （* と # がバッファの語から作ったパターン）は残さない（SaveHistory）。
type historyData struct {
	Cmd    []historyRecord `json:"cmd"`
	Search []historyRecord `json:"search"`
}

// historyRecord は、historyData の 1 件である。
type historyRecord struct {
	Text   string `json:"text"`
	Delim  string `json:"delim,omitempty"`
	TimeMs int64  `json:"timeMs"`
}

// LoadHistory は、置き場 dir の state.json から、コマンドラインと検索の入力の履歴を読む（FR-449）。
// state.json が無い、読めない、壊れている、項目が無い、項目が新しい版のもの（ErrNewerItem）であるときは、空の履歴を返し、
// 無い以外の誤りを err で返す（呼び出し側は、起動を止めずに、空の履歴で始める）。
// 壊れた記録（区切りの文字が / と ? と空のどれでもない、text が空）は読み飛ばす。
//
// req: FR-449
func LoadHistory(dir string) (Histories, error) {
	st, err := ReadState(dir)
	if err != nil {
		return Histories{}, err
	}
	var d historyData
	if ok, err := st.Item(HistoryItem, HistoryFormat, &d); !ok {
		return Histories{}, err
	}
	return Histories{Cmd: fromRecords(d.Cmd, false), Search: fromRecords(d.Search, true)}, nil
}

// SaveHistory は、server の入力の履歴 h を、置き場 dir の state.json へ、読み直した履歴と合わせて残す（FR-449）。
// limit は、コマンドラインと検索の履歴のそれぞれに残す件数の上限（commandLine.historySize）である。
//
// 同じ state.json を、tmux の window ごとの server が書く。後から書いた server が先に書いた server の履歴を消さないよう、
// UpdateState の中で、読み直した履歴と h を MergeHistory で合わせて書く。ほかの項目は消さない。
// 項目が新しい版で書かれていれば、書かずに ErrNewerItem を返す（呼び出し側は警告にしない）。
//
// req: FR-449
func SaveHistory(dir string, h Histories, limit int) error {
	return UpdateState(dir, func(st *State) error {
		var old historyData
		if _, err := st.Item(HistoryItem, HistoryFormat, &old); err != nil {
			return err
		}
		d := historyData{
			Cmd:    toRecords(MergeHistory(fromRecords(old.Cmd, false), h.Cmd, limit), false),
			Search: toRecords(MergeHistory(fromRecords(old.Search, true), h.Search, limit), true),
		}
		return st.SetItem(HistoryItem, HistoryFormat, d)
	})
}

// MergeHistory は、state.json から読み直した履歴 file と、server の履歴 mine（どちらも古い順）を合わせた、古い順の履歴を返す。
//
//   - 2 つの並びを時刻の順に合わせる。時刻が同じなら file を先（古い側）に置く。それぞれの並びの中の順は変えない
//   - 同じ中身（Text と Delim）の行は、合わせた並びで最も新しい 1 件だけを残す（積み直した server の時刻を採る）
//   - limit 件を超えたら、古いほうから捨てる。limit が 0 以下なら空を返す
//
// Neovim 0.12.5 の shada と同じく、行ごとの時刻で合わせる（2026-12-21 に、2 つのインスタンスが交互に終わったときに両方の履歴が残り、
// 後から終えたインスタンスが読み込んだ古い行より、先に終えたインスタンスが積み直した行を新しいとすることを確かめた）。
// server の履歴には起動のときに読んだ行も時刻ごと入っているので、ほかの server が後から積み直した行は、そちらの時刻で並ぶ。
//
// req: FR-449
func MergeHistory(file, mine []HistoryEntry, limit int) []HistoryEntry {
	if limit <= 0 {
		return nil
	}
	merged := make([]HistoryEntry, 0, len(file)+len(mine))
	i, j := 0, 0
	for i < len(file) || j < len(mine) {
		if j >= len(mine) || (i < len(file) && !mine[j].Time.Before(file[i].Time)) {
			merged = append(merged, file[i])
			i++
			continue
		}
		merged = append(merged, mine[j])
		j++
	}
	type key struct {
		text  string
		delim rune
	}
	last := map[key]int{}
	for k, e := range merged {
		last[key{e.Text, e.Delim}] = k
	}
	out := make([]HistoryEntry, 0, len(last))
	for k, e := range merged {
		if last[key{e.Text, e.Delim}] == k {
			out = append(out, e)
		}
	}
	if over := len(out) - limit; over > 0 {
		out = out[over:]
	}
	return out
}

// fromRecords は、state.json の記録を履歴の行にする。search が false（コマンドラインの履歴）なら、区切りの文字を ':' にする。
// 壊れた記録は読み飛ばす。
func fromRecords(recs []historyRecord, search bool) []HistoryEntry {
	out := make([]HistoryEntry, 0, len(recs))
	for _, r := range recs {
		if r.Text == "" {
			continue
		}
		e := HistoryEntry{Text: r.Text, Delim: ':', Time: time.UnixMilli(r.TimeMs)}
		if search {
			switch r.Delim {
			case "/", "?":
				e.Delim = rune(r.Delim[0])
			case "":
				e.Delim = 0
			default:
				continue
			}
		}
		out = append(out, e)
	}
	return out
}

// toRecords は、履歴の行を state.json の記録にする。正しくない UTF-8 を含む行は、JSON の文字列で表せない（encoding/json が
// U+FFFD に替える）ので残さない。
func toRecords(entries []HistoryEntry, search bool) []historyRecord {
	out := make([]historyRecord, 0, len(entries))
	for _, e := range entries {
		if e.Text == "" || !utf8.ValidString(e.Text) {
			continue
		}
		r := historyRecord{Text: e.Text, TimeMs: e.Time.UnixMilli()}
		if search && e.Delim != 0 {
			r.Delim = string(e.Delim)
		}
		out = append(out, r)
	}
	return out
}

// historyData を json.Marshal で書くとき、空の並びを null でなく [] にする。
func (d historyData) MarshalJSON() ([]byte, error) {
	type plain historyData
	if d.Cmd == nil {
		d.Cmd = []historyRecord{}
	}
	if d.Search == nil {
		d.Search = []historyRecord{}
	}
	data, err := json.Marshal(plain(d))
	if err != nil {
		return nil, fmt.Errorf("persist: %w", err)
	}
	return data, nil
}
