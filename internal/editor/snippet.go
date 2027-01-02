package editor

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/complete"
	"github.com/piplupflipper/vi-imitation/internal/config"
	"github.com/piplupflipper/vi-imitation/internal/snippet"
	"github.com/piplupflipper/vi-imitation/internal/ui"
)

// スニペットの候補（FR-492、FR-493。基本設計 6.3 の 2/2 の「スニペット」）。
//
// 設定の snippets に書いた JSON ファイルを、最初の画面を描いた後に別の goroutine で読み（loadSnippets）、ファイルの種類ごとの表
// （snippetTable）にする。インサートモードの補完（insertcomplete.go）は、一覧を絞り込み直すたびに、表からカーソルの前の文字に合う候補を
// 選び（snippetTable.match）、提供者の答えの候補と 1 つの一覧にまとめる（complete.Options.Local）。問い合わせを挟まないので、提供者の
// 無いバッファでも、答えを待っている間も出る。
//
// 確定した後の、本文の挿入と入力位置の移動は、snippetsession.go にある。

// snippetEntry は、候補に出す 1 つの名前と、そのスニペットである。
type snippetEntry struct {
	// label は、打つ名前（prefix の 1 つ）である。
	label string
	// angle は、本文が < で始まり、< に続けて打った名前（<details）でも出すことである。
	// only は、< から打ったときだけ出すことである（設定の requireAngleBracket）。
	angle, only bool
	// text は、既定の文字列を入れた本文で、同じ候補の判定と説明の窓に使う。
	text string
	sn   *config.Snippet
}

// snippetTable は、1 つのファイルの種類の候補である。読んだ後は変わらない。
type snippetTable struct {
	entries []snippetEntry
	// longest は、名前の最大の文字数である。カーソルの前をどこまで見るかを決める。
	longest int
}

// buildSnippetTables は、読んだスニペットを、ファイルの種類ごとの表にする。並びは、設定とファイルに書いた順である。
// requireAngleBracket の項目では、本文が < で始まらないスニペットは、< から打つことが無いので入れない（html.json の属性の class など）。
//
// req: FR-492, FR-493
func buildSnippetTables(files []config.SnippetFile) map[string]*snippetTable {
	tables := map[string]*snippetTable{}
	for _, f := range files {
		var entries []snippetEntry
		longest := 0
		for i := range f.Snippets {
			sn := &f.Snippets[i]
			text := sn.Body.Expand(snippet.Layout{}).Text
			angle := strings.HasPrefix(text, "<")
			if f.Source.RequireAngleBracket && !angle {
				continue
			}
			for _, p := range sn.Prefixes {
				entries = append(entries, snippetEntry{label: p, angle: angle, only: f.Source.RequireAngleBracket, text: text, sn: sn})
				longest = max(longest, utf8.RuneCountInString(p))
			}
		}
		types := slices.Clone(f.Source.FileTypes)
		slices.Sort(types)
		for _, ft := range slices.Compact(types) {
			t := tables[ft]
			if t == nil {
				t = &snippetTable{}
				tables[ft] = t
			}
			t.entries = append(t.entries, entries...)
			t.longest = max(t.longest, longest)
		}
	}
	return tables
}

// match は、行の中身 text のカーソル at の前に打った文字に合う候補を返す（complete.Options.Local）。
//
// 名前ごとに、合う文字の始まりを次の順に探し、最初に合ったものを使う。照合は、ほかの候補と同じ ext.MatchCompletion である。
//
//   - 本文が < で始まるスニペットは、カーソルの前の最後の < から（置き換える範囲は < を含む）
//   - 空白を挟まずに続く文字の中の、語の途中でない位置を、前から順に（div. や ! のように、語の文字でない文字を含む名前にも合わせるため）
//
// ただし、< のすぐ後ろから始まる名前には、本文が < で始まるスニペットだけを出し（<b で **…** を入れても < が残るだけのため）、
// </ のすぐ後ろから始まる名前（終了タグ）には何も出さない。
// invoked（<C-@> で求めた）なら、カーソルの前が語の文字でないとき、打った文字が無いものとして、< から打つと決めたもののほかを全部返す。
//
// 1 打鍵ごとに呼ぶ。見るのは、名前の最大の長さまでの、カーソルの前の文字だけなので、時間は行の長さに依らず、候補の数に比例する。
//
// req: FR-492, FR-493
func (t *snippetTable) match(text string, at int, invoked bool) []complete.Item {
	starts, angle := t.starts(text, at)
	prev, _ := utf8.DecodeLastRuneInString(text[:at])
	invoked = invoked && (at == 0 || !ext.IsCompletionWordRune(prev))
	var items []complete.Item
	for i := range t.entries {
		en := &t.entries[i]
		start, filter, ok := 0, en.label, false
		if en.angle && angle >= 0 {
			filter = "<" + en.label
			start = angle
			ok, _ = ext.MatchCompletion(text[angle:at], filter)
		}
		if !ok && !en.only {
			filter = en.label
			for _, s := range starts {
				if ok, _ = ext.MatchCompletion(text[s:at], filter); ok {
					start = s
					break
				}
			}
			if !ok && invoked {
				start, ok = at, true
			}
		}
		if ok {
			items = append(items, complete.Item{
				Label: en.label, Filter: filter, Text: en.text, Start: start, End: at, Kind: ext.CompletionKindSnippet, Index: i,
			})
		}
	}
	return items
}

// starts は、名前の始まりになりうる位置を前から順に返す。angle は、カーソルの前の最後の < の位置で、無ければ -1 である（match の doc）。
func (t *snippetTable) starts(text string, at int) (starts []int, angle int) {
	angle = -1
	// カーソルから、空白か、名前の最大の長さ（と < の 1 文字）まで戻る。
	lo, n := at, 0
	for lo > 0 && n <= t.longest {
		r, size := utf8.DecodeLastRuneInString(text[:lo])
		if unicode.IsSpace(r) {
			break
		}
		lo -= size
		n++
	}
	prev := ' '
	if lo > 0 {
		prev, _ = utf8.DecodeLastRuneInString(text[:lo])
	}
	for i, r := range text[lo:at] {
		s := lo + i
		inWord := ext.IsCompletionWordRune(prev) && ext.IsCompletionWordRune(r)
		if before := text[:s]; !inWord && !strings.HasSuffix(before, "<") && !strings.HasSuffix(before, "</") {
			starts = append(starts, s)
		}
		if r == '<' {
			angle = s
		}
		prev = r
	}
	return starts, angle
}

// snippetTable は、バッファ bs のファイルの種類のスニペットの表を返す。無ければ nil である。
func (e *Editor) snippetTable(bs *bufferState) *snippetTable {
	if len(e.insertComplete.snippets) == 0 {
		return nil
	}
	return e.insertComplete.snippets[bs.fileType()]
}

// loadSnippets は、設定の snippets のファイルを別の goroutine で読み、終わったらイベントループに表を渡す（snippetsLoaded）。
// 起動の画面とキーの処理を待たせないように、最初の画面を描いた後に呼ぶ（NFR-05）。設定に無ければ何もしない。
//
// req: FR-492
func (e *Editor) loadSnippets() {
	srcs, stop := e.cfg.Snippets, e.stop
	if len(srcs) == 0 {
		return
	}
	go func() {
		defer e.recoverPanic()
		files, problems, skipped := config.LoadSnippets(srcs)
		tables := buildSnippetTables(files)
		select {
		case e.inspect <- func() { e.here().snippetsLoaded(tables, problems, skipped) }:
		case <-stop:
		}
	}()
}

// snippetsLoaded は、読んだスニペットの表 tables を使い始め、誤り problems を、起動のときの設定の誤りと同じ形で知らせる。
// skipped（変数を使うなど、候補に出せないスニペット）はログにだけ書く。
//
// req: FR-492
func (e session) snippetsLoaded(tables map[string]*snippetTable, problems, skipped []error) {
	e.insertComplete.snippets = tables
	for _, s := range skipped {
		e.log.Info("スニペットを候補に出さない", "reason", s)
	}
	if len(problems) == 0 {
		return
	}
	shown := make([]error, len(problems))
	for i, p := range problems {
		e.log.Warn("設定の誤り", "err", p)
		// 画面の 1 行に位置と内容が入るように、パスはファイルの名前だけにする（cmd/vi-imitation の shortProblem と同じ）。
		if ce := (*config.Error)(nil); errors.As(p, &ce) {
			short := *ce
			short.Path = filepath.Base(ce.Path)
			p = &short
		}
		shown[i] = p
		e.noteMessage(ui.Message{Text: p.Error(), Level: ui.MessageError})
	}
	if (e.message.Text != "" && e.message.Level == ui.MessageError) || e.keepsHitEnter() {
		return // 先に出ている誤りを残す。全件は :messages にある
	}
	e.message = ui.Message{Text: problemsText(shown), Level: ui.MessageError}
}
