package tsparser

import (
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/extmgr"
)

// receiveReportInterval は、受信の進み具合を progress/report の report で送る間隔の下限である（仮）。
// 言語サーバーを mise で入れるときの進み具合（cmd/vi-imitation-ext-lsp の miseLineInterval）と同じにしてある。
const receiveReportInterval = time.Second

// reporter は、1 つのパーサの用意の進み具合を、1 つの識別子の progress/report で送る（FR-178、FR-401）。
//
// 用意は、取得（継ぐパーサがあれば、その取得が先）とビルドの段階からなる。段階ごとに begin を送る。
// 続いている識別子の begin は、本体の並びの位置を変えずに進み具合を始め直す（基本設計 6.7 の「種類ごとの扱い」）。
// report では百分率を消せない（省くと前の値が残る）ので、前の段階の百分率を消すのに使う。
type reporter struct {
	send func(ext.ProgressReportParams)
	// token と title は、識別子と表題である。
	token, title string
	// message は、今の段階の本文である。
	message string
	// shown は、今の段階で最後に送った受信の進み具合である。送っていなければ、Percentage が負である。
	shown extmgr.Receiving
	// sent は、最後に report を送った時刻である。段階をまたいで数える。
	sent time.Time
}

// phase は、本文が message の段階を始める。前の段階の百分率は消える。
func (r *reporter) phase(message string) {
	r.message, r.shown = message, extmgr.Receiving{Percentage: -1}
	r.send(ext.ProgressReportParams{Token: r.token, Kind: ext.ProgressBegin, Title: r.title, Message: message})
}

// receiving は、受信の進み具合 p を、今の段階の本文の後ろの量と速度と、百分率で送る。extmgr.CheckoutOptions.Progress に渡す。
// 前に送ってから receiveReportInterval が過ぎていないものと、前に送ったものと同じものは送らない。
// 受信が始まったことの知らせ（Percentage が負）では、前の受信（失敗した 1 コミットだけの取得など）の値が出ていれば、段階を始め直して消す。
//
// req: FR-401
func (r *reporter) receiving(p extmgr.Receiving) {
	if p.Percentage < 0 {
		if r.shown.Percentage >= 0 {
			r.phase(r.message)
		}
		return
	}
	if p == r.shown || time.Since(r.sent) < receiveReportInterval {
		return
	}
	r.shown, r.sent = p, time.Now()
	message := r.message
	if p.Size != "" {
		message += " " + p.Size + " | " + p.Speed
	}
	r.send(ext.ProgressReportParams{
		Token: r.token, Kind: ext.ProgressReport, Message: message, Percentage: ext.Percent(p.Percentage),
	})
}

// end は、進み具合を本文 message で終える。
func (r *reporter) end(message string, failed bool) {
	r.send(ext.ProgressReportParams{Token: r.token, Kind: ext.ProgressEnd, Message: message, Failed: failed})
}
