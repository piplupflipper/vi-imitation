package editor

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
	"github.com/piplupflipper/vi-imitation/internal/rpc"
)

// 拡張機能がファイルと行を指定してブレークポイントを足し、消す口（ext の breakpoint.go。基本設計 5.3 の
// 「#721 のブレークポイントを足し、消す口」。FR-443）。
//
// 本体はブレークポイントの列を持たず（基本設計 6.4）、確かめたリクエストを breakpoint.toggle の提供者へ breakpoint/apply で中継する。
// 中継は Host.Send で送り、提供者の応答をイベントループで待たない（待つ間も描画とキーと、ほかの拡張機能のリクエストを処理する）。

// breakpointJob は、1 件の breakpoint/edit の中継である。提供者ごとに breakpoint/apply を送り、すべての応答がそろったら答える。
type breakpointJob struct {
	req *exthost.BreakpointEditRequest
	// pending は、応答を待っている breakpoint/apply の数である。
	pending int
	// reasons は、失敗した提供者の理由である。空なら成功である。
	reasons []string
	// notFound は、提供者が、一致するものが無かったと返した消すものである（ext.BreakpointEditResult.NotFound）。
	notFound []ext.BreakpointLocation
}

// breakpointTag は、breakpoint/apply の問い合わせの Tag（exthost.SendOptions.Tag）である。
type breakpointTag struct {
	job *breakpointJob
	// ext は、送った提供者の ID である。
	ext string
}

// breakpointEditRequest は、拡張機能の breakpoint/edit を処理する（ext.MethodBreakpointEdit の doc）。
//
// 次のどれかなら、どの提供者へも送らずに OK を false にした結果と理由で答える。
//
//   - パスが絶対パスでないか、行が 1 未満（ext.BreakpointEditParams.Check）
//   - 足すファイルが、本体で開いていなくて、無いか通常のファイルでない
//   - 足す行が、ファイルの行数を超える。本体で開いていればバッファの行数（保存していない編集を含む）、開いていなければファイルの行数で数える
//   - ファイルの種類（開いていればバッファの種類、開いていなければ名前から決めた種類）で breakpoint.toggle の提供者が無い
//
// 消すものは、ファイルが無くても行数を超えても受け付ける（消したファイルに置いたものを、呼んだ拡張機能が片付けられるように）。
// パスは filepath.Clean で整えてから提供者へ送る（バッファのパスと同じ形。基本設計 6.7）。
//
// req: FR-443
func (e *Editor) breakpointEditRequest(ev *exthost.BreakpointEditRequest) {
	fail := func(format string, args ...any) {
		_ = ev.Reply(ext.BreakpointEditResult{OK: false, Reason: fmt.Sprintf(format, args...)})
	}
	if err := ev.Params.Check(); err != nil {
		fail("%v", err)
		return
	}
	// 提供者ごとに要素を分ける。提供者の並びは、最初に要素が当たった順にする。
	groups := map[string]*ext.BreakpointEditParams{}
	var order []string
	group := func(path string) (*ext.BreakpointEditParams, error) {
		ft := e.fileTypeOfPath(path)
		id, ok := e.host.Provider(ext.OpBreakpointToggle, ft)
		if !ok {
			return nil, fmt.Errorf("%w: %s", errNoProvider(ext.OpBreakpointToggle, ft), path)
		}
		g := groups[id]
		if g == nil {
			g = &ext.BreakpointEditParams{}
			groups[id] = g
			order = append(order, id)
		}
		return g, nil
	}
	lines := map[string]int{}
	for i, b := range ev.Params.Remove {
		b.Path = filepath.Clean(b.Path)
		b.Condition = ""
		g, err := group(b.Path)
		if err != nil {
			fail("remove[%d]: %v", i, err)
			return
		}
		g.Remove = append(g.Remove, b)
	}
	for i, b := range ev.Params.Add {
		b.Path = filepath.Clean(b.Path)
		b.Condition = strings.TrimSpace(b.Condition)
		n, ok := lines[b.Path]
		if !ok {
			var err error
			if n, err = e.lineCountOfPath(b.Path); err != nil {
				fail("add[%d]: %v", i, err)
				return
			}
			lines[b.Path] = n
		}
		if b.Line > n {
			fail("add[%d]: 行 %d がファイルの行数（%d 行）を超える: %s", i, b.Line, n, b.Path)
			return
		}
		g, err := group(b.Path)
		if err != nil {
			fail("add[%d]: %v", i, err)
			return
		}
		g.Add = append(g.Add, b)
	}
	if len(order) == 0 {
		_ = ev.Reply(ext.BreakpointEditResult{OK: true})
		return
	}
	job := &breakpointJob{req: ev}
	for _, id := range order {
		var res ext.BreakpointEditResult
		if _, err := e.host.Send(id, ext.MethodBreakpointApply, groups[id], exthost.SendOptions{
			Tag: breakpointTag{job: job, ext: id}, Into: &res,
		}); err != nil {
			job.reasons = append(job.reasons, fmt.Sprintf("拡張機能 %s へ送れない: %v", id, err))
			continue
		}
		job.pending++
	}
	if job.pending == 0 {
		job.finish()
	}
}

// breakpointApplied は、breakpoint/apply の応答（か失敗）を受け、すべての提供者の応答がそろったら breakpoint/edit に答える。
//
// req: FR-443
func (e *Editor) breakpointApplied(t breakpointTag, qr *exthost.QueryResult) {
	job := t.job
	job.pending--
	var re *rpc.Error
	switch {
	case errors.As(qr.Err, &re) && re.Code == rpc.CodeMethodNotFound:
		// 0.44.0 までの ext/server で作った提供者。
		job.reasons = append(job.reasons, fmt.Sprintf("拡張機能 %s はファイルと行を指定したブレークポイントに対応していない", t.ext))
	case qr.Err != nil:
		job.reasons = append(job.reasons, fmt.Sprintf("拡張機能 %s: %v", t.ext, qr.Err))
	default:
		res, ok := qr.Value().(*ext.BreakpointEditResult)
		if ok {
			job.notFound = append(job.notFound, res.NotFound...)
		}
		if ok && !res.OK {
			reason := res.Reason
			if reason == "" {
				reason = "失敗した"
			}
			job.reasons = append(job.reasons, fmt.Sprintf("拡張機能 %s: %s", t.ext, reason))
		}
	}
	if job.pending == 0 {
		job.finish()
	}
}

// finish は、集めた結果で breakpoint/edit に答える。提供者が返した NotFound は、失敗した提供者があっても、すべてつないで返す。
// 呼んだ拡張機能が取り消していれば、答えても届かない（害は無い）。
func (j *breakpointJob) finish() {
	res := ext.BreakpointEditResult{OK: true, NotFound: j.notFound}
	if len(j.reasons) > 0 {
		res.OK, res.Reason = false, strings.Join(j.reasons, "; ")
	}
	_ = j.req.Reply(res)
}

// openBufferOfPath は、パスが path（filepath.Clean で整えた絶対パス）のバッファを返す。開いていなければ nil。
func (e *Editor) openBufferOfPath(path string) *bufferState {
	for _, bs := range e.bufs {
		if bs.path == path {
			return bs
		}
	}
	return nil
}

// fileTypeOfPath は、path のファイルの種類を返す。開いていればバッファの種類、開いていなければ名前から決めた種類
// （fileTypeByName。中身の shebang は読まない）である。
func (e *Editor) fileTypeOfPath(path string) string {
	if bs := e.openBufferOfPath(path); bs != nil {
		return bs.fileType()
	}
	return e.fileTypeByName(path)
}

// lineCountOfPath は、path の行数を返す。開いていればバッファの行数、開いていなければファイルの行数（fileLineCount）である。
// 開いていなくて、ファイルが無いか、通常のファイルでないか、読めなければ、利用者に見せる誤りを返す。
func (e *Editor) lineCountOfPath(path string) (int, error) {
	if bs := e.openBufferOfPath(path); bs != nil {
		return bs.buf.LineCount(), nil
	}
	st, err := os.Stat(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return 0, fmt.Errorf("ファイルが無い: %s", path)
	case err != nil:
		return 0, fmt.Errorf("ファイルを調べられない: %w", err)
	case !st.Mode().IsRegular():
		return 0, fmt.Errorf("通常のファイルでない: %s", path)
	}
	n, err := fileLineCount(path)
	if err != nil {
		return 0, fmt.Errorf("ファイルを読めない: %w", err)
	}
	return n, nil
}

// fileLineCount は、path のファイルの行数を、Vim が開いたときと同じく数える。
// 改行の数に、最後の改行の後に文字があれば 1 を足す。空のファイルは 1 行である（Vim の空のバッファと同じ）。
// 中身は読み込まずに、少しずつ読んで数える。
func fileLineCount(path string) (int, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer func() { _ = f.Close() }()
	n, last := 0, byte('\n')
	buf := make([]byte, 64<<10)
	for {
		k, err := f.Read(buf)
		for _, c := range buf[:k] {
			if c == '\n' {
				n++
			}
		}
		if k > 0 {
			last = buf[k-1]
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return 0, err
		}
	}
	if last != '\n' {
		n++
	}
	return max(n, 1), nil
}
