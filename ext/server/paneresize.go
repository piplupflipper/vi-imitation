package server

import (
	"context"
	"errors"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/rpc"
)

// この節は、開いているペインの幅を変える口（pane/resize。ext の paneresize.go。API 0.46.0 から。#736。FR-451）を扱う。

// ResizePanes は、本体へ pane/resize を送り、左から右へ隣り合って並ぶペインの幅を 1 回で変えさせる（ext.MethodPaneResize の doc）。
// 本体は境目を動かし終えてから応答し、結果の Cells は動かした後の各ペインの桁数である。
// p が ext.PaneResizeParams.Validate を通らなければ、送らずにその誤りを返す。
// Edit と同じく、ループの上から呼ぶと ErrEditInHandler を返す。
//
// herdr app では mod に頼むので、応答は秒の単位になり、mod が終えるのを待つ期限（40 秒）まで遅れうる。40 秒より短い期限の ctx を渡さない。
// この 40 秒は、期限を過ぎた後に本体が依頼を取り下げる時間（最大 3 秒）を含まない。
// 処理中のペインの分割があれば、本体はその終わりを待ってから動かすので、その分さらに遅れうる。
// 端末多重化ソフトが大きさを変えられない（外、herdr、古い herdr app の mod）ときは、IsPaneUnsupported が真になる誤りが返る。
// 古い本体（0.45.0 まで）は MethodNotFound の誤りで答える（ext.MethodPaneResize の doc）。
func (s *Server) ResizePanes(ctx context.Context, p ext.PaneResizeParams) (ext.PaneResizeResult, error) {
	if err := p.Validate(); err != nil {
		return ext.PaneResizeResult{}, err
	}
	return call[ext.PaneResizeResult](ctx, s, ext.MethodPaneResize, p)
}

// IsPaneUnsupported は、err が、端末多重化ソフトがペインの大きさを変えられないことを表す誤りの応答（code が ext.ErrorCodePaneUnsupported）
// かを返す。ResizePanes が返した誤りに使う。
func IsPaneUnsupported(err error) bool {
	var re *rpc.Error
	return errors.As(err, &re) && re.Code == ext.ErrorCodePaneUnsupported
}
