package editor

import (
	"slices"
	"strings"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/buffer"
	"github.com/piplupflipper/vi-imitation/internal/command"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
)

// ヘルプの語の一覧の窓の待ち（#759。FR-461。基本設計 7.2 の「ヘルプの語の一覧」）。
//
// 待つ間のキーの扱い、待ちの終わり方、別の client との関係は、拡張機能が開く窓の待ち（windowwait.go）が受け持つ。
// ここには、頼む内容、頼んだ一覧の見分け、一覧を開けないときに代わりに出すもの（目次か語の説明）を置く。

// helpOpening は、一覧の窓を待っていることの知らせである。
const helpOpening = "ヘルプの語の一覧を開いています（<Esc> でやめる）"

// helpListTitle は、標準のファインダーの、ヘルプの語の一覧の見出しの始まりである（cmd/vi-imitation-ext-finder の listItems）。
const helpListTitle = "ヘルプ"

// startHelpWait は、拡張機能 owner に、語 word の一覧を頼み、窓が出るのを待ち始める。頼めなければ誤りを返す。
func (e *Editor) startHelpWait(bs *bufferState, b *buffer.Buffer, owner, word string, cursor buffer.Position) error {
	e.syncChanges(bs, bs.state.PendingChanges())
	back := e.helpTrail()
	return e.startWindowWait(&windowWait{
		ext: owner, notice: helpOpening,
		// 同じ拡張機能のほかのファインダー（<Space>ff）とは、見出しと入力の中身で見分ける。
		matches: func(p *ext.PopupOpenParams) bool {
			c := p.Component
			return c.Kind == ext.ViewFinder && c.Text == word && strings.HasPrefix(c.Title, helpListTitle)
		},
		opened: func(f *floatState) bool {
			if f.kind != floatFinder {
				return false
			}
			f.helpBack = back
			return true
		},
		fallback: func(err error) error {
			e.noteHelpListFailed(word, err)
			return e.openHelp(word)
		},
	}, ext.MethodCommandExecute, ext.CommandExecuteParams{
		Buffer: bs.id, Version: ext.Version(b.Version()), ID: finderHelpCommand, Cursor: toExtPos(cursor),
		Args: commandArgs(command.ActionQuery{Text: word}), Sync: true, Withheld: e.host.Withheld(bs.id),
	})
}

// helpTrail は、読み込んでいる client がヘルプの窓を出していれば、一覧から選んだ後に戻れるように、見ていたところの並びを返す。
func (e *Editor) helpTrail() []helpVisit {
	f := e.helpFloat()
	if f == nil {
		return nil
	}
	return append(slices.Clone(f.help.back), e.helpVisit(f))
}

// helpListOpened は、拡張機能 extID が窓 f を開いたことを、窓の待ちに伝える（windowOpened）。popup/open の処理が呼ぶ。
func (e *Editor) helpListOpened(extID string, f *floatState) { e.windowOpened(extID, f) }

// refuseLateHelpList は、popup/open の ev が、待つのをやめた窓なら、開かずに true を返す（refuseLateWindow）。popup/open の処理が呼ぶ。
func (e *Editor) refuseLateHelpList(ev *exthost.PopupOpenRequest) bool { return e.refuseLateWindow(ev) }
