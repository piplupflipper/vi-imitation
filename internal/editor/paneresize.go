package editor

import (
	"errors"
	"fmt"
	"slices"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
	"github.com/piplupflipper/vi-imitation/internal/rpc"
)

// 拡張機能が開いているペインの幅を変える口（pane/resize。ext の paneresize.go。#736。FR-451）。
//
// イベントループは、拡張機能が View か Buffer で指したペインを、端末多重化ソフトのペインの識別子に引き（resizeTarget）、
// Config.ResizePanes を別の goroutine で呼ぶ。境目を動かすのは端末多重化ソフトの層（internal/mux の Resizer）で、
// 動かし終えて Config.ResizePanes が戻ったら、その goroutine から応答する（イベントループを待たせない）。

// PaneResize は、Config.ResizePanes に渡す 1 つのペインと、その幅の指定である（ext.PaneSize の View と Buffer をペインの識別子に引いたもの）。
type PaneResize struct {
	// Pane は、端末多重化ソフトのペインの識別子（tmux のペインの ID、herdr app の端末の番地）である。
	Pane string
	// Cells と Percent は、ext.PaneSize の Cells と Percent のままである（狙いの桁数の決め方は ext の paneresize.go の doc）。
	Cells, Percent int
}

// ErrResizeUnsupported は、端末多重化ソフトがペインの大きさを変えられないことを表す（端末多重化ソフトの外、herdr、古い herdr app の mod）。
// Config.ResizePanes がこれを包んだ誤りを返したら、pane/resize を ext.ErrorCodePaneUnsupported の誤りで断る。
var ErrResizeUnsupported = errors.New("editor: the terminal multiplexer cannot resize panes")

// ErrResizeLayout は、指したペインが左から右へ隣り合って並んでいないか、狙いの幅が 1 桁に満たないことを表す。
// Config.ResizePanes がこれを包んだ誤りを返したら、pane/resize を JSON-RPC の Invalid params の誤りで断る。
var ErrResizeLayout = errors.New("editor: the panes cannot be resized as requested")

// errResizeNoPane は、指したものにペインが無い（中央のポップアップの部品、ペインを知らない client）ことを表す（resizeTarget）。
// 端末多重化ソフトの外なら対応していない誤りに、中なら params の誤りにする（paneResizeRequest）。
var errResizeNoPane = errors.New("no pane")

// paneResizeRequest は、拡張機能の pane/resize を処理する（ext.MethodPaneResize の doc。#736。FR-451）。
// 指したペインを resizeTarget で引き、引けなければ誤りで断る。同じペインを 2 回指したら断る。
// 引けたら、Config.ResizePanes を別の goroutine で呼び、戻ったら応答する。誤りは、ErrResizeUnsupported なら
// ext.ErrorCodePaneUnsupported、ErrResizeLayout なら Invalid params、それ以外は内部の誤りのコードで返す。
//
// req: FR-451
func (e *Editor) paneResizeRequest(ev *exthost.PaneResizeRequest) {
	resize := e.cfg.ResizePanes
	if resize == nil {
		_ = ev.ReplyError(paneUnsupported(ErrResizeUnsupported))
		return
	}
	list := make([]PaneResize, 0, len(ev.Params.Panes))
	for i, s := range ev.Params.Panes {
		pane, err := e.resizeTarget(ev.Extension, s)
		if errors.Is(err, errResizeNoPane) {
			if !e.inMultiplexer() {
				_ = ev.ReplyError(paneUnsupported(ErrResizeUnsupported))
				return
			}
			err = invalidParams("panes[%d] is not shown in a split pane", i)
		}
		if err != nil {
			_ = ev.ReplyError(err)
			return
		}
		if j := slices.IndexFunc(list, func(r PaneResize) bool { return r.Pane == pane }); j >= 0 {
			_ = ev.ReplyError(invalidParams("panes[%d] and panes[%d] are the same pane", j, i))
			return
		}
		list = append(list, PaneResize{Pane: pane, Cells: s.Cells, Percent: s.Percent})
	}
	go func() {
		defer e.recoverPanic()
		cells, err := resize(list)
		switch {
		case err == nil:
			_ = ev.Reply(ext.PaneResizeResult{Cells: cells})
		case errors.Is(err, ErrResizeUnsupported):
			_ = ev.ReplyError(paneUnsupported(err))
		case errors.Is(err, ErrResizeLayout):
			_ = ev.ReplyError(invalidParams("%v", err))
		default:
			e.log.Warn("pane/resize のペインの幅を変えられない", "err", err)
			_ = ev.ReplyError(err)
		}
	}()
}

// paneUnsupported は、pane/resize を断る ext.ErrorCodePaneUnsupported の誤りを返す。
func paneUnsupported(err error) error {
	return &rpc.Error{Code: ext.ErrorCodePaneUnsupported, Message: err.Error()}
}

// resizeTarget は、拡張機能 extID の pane/resize の 1 つの要素 s が指すペインの識別子を返す。
// View なら、その拡張機能が開いた部品のうち、分割したペインに出し、ペインの部品の client が繋いだもののペイン（Hello の Pane）である。
// Buffer なら、そのバッファをタブに持つ編集の client のペインである（paneAnchor と同じ引き方）。
// 中央のポップアップの部品と、ペインを知らない client（端末多重化ソフトの外）は errResizeNoPane を返す。
// ほかに引けないもの（知らない部品、部品の client がまだ繋いでいない、どの client のタブでもないバッファ、ポップアップの中の client）は、
// Invalid params の誤りを返す。
//
// req: FR-451
func (e *Editor) resizeTarget(extID string, s ext.PaneSize) (string, error) {
	if s.View != 0 {
		_, f := e.findViewFloat(extID, s.View)
		switch {
		case f == nil:
			return "", invalidParams("view %d is not open", s.View)
		case !f.pane:
			return "", fmt.Errorf("view %d: %w", s.View, errResizeNoPane)
		case f.remote == nil || f.remote.muxPane == "":
			return "", invalidParams("the pane client of view %d has not connected yet", s.View)
		}
		return f.remote.muxPane, nil
	}
	bs := e.findBuffer(s.Buffer)
	if bs == nil || bs.view.owner == nil || !bs.view.owner.attached() {
		return "", invalidParams("buffer %d is not a tab of any client", s.Buffer)
	}
	if bs.view.owner.info.InPopup {
		return "", invalidParams("buffer %d is a tab of a client in a popup", s.Buffer)
	}
	if bs.view.owner.info.Pane == "" {
		return "", fmt.Errorf("buffer %d: %w", s.Buffer, errResizeNoPane)
	}
	return bs.view.owner.info.Pane, nil
}

// inMultiplexer は、どれかの client がペインを知らせている（端末多重化ソフトの中で動いている）かを返す。
func (e *Editor) inMultiplexer() bool {
	return slices.ContainsFunc(e.clients, func(c *clientView) bool { return !c.detached && c.info.Pane != "" })
}
