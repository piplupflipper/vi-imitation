package editor

import (
	"errors"
	"fmt"
	"strings"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/editcmd"
	"github.com/piplupflipper/vi-imitation/internal/exthost"
	"github.com/piplupflipper/vi-imitation/internal/input"
)

// この節は、拡張機能の宣言ファイルの contributes.popupKeys の読み込みである。

// popupKeyBinding は、contributes.popupKeys の 1 項目を、キーの列にしたものである。
type popupKeyBinding struct {
	keys []editcmd.Key
	id   string
	// selects は、action が select（ext.PopupKeySelect）で、view/key の代わりに <CR> と同じく選ぶことを表す。
	selects bool
	// child は、action が子を切り替える操作（ext.PopupKeyChildNext など）のときの向き（next、prev、first、last）である。
	// 空なら子を切り替える操作でない（moveChild）。
	child string
	// children は、キーを効かせる切り替えの部品の子の ID の列（ext.Contribution.Children）である。空なら、どの部品でも効く（FR-271）。
	children []string
	// sync は、マクロとドットリピートの再生中に view/key の代わりに view/keySync を送り、応答を待つことを表す
	// （ext.Contribution.Sync。FR-19、FR-315。keysync.go）。
	sync bool
}

// loadPopupKeys は、拡張機能の宣言ファイルの contributes.popupKeys を、拡張機能ごとのキーの列の表にする（FR-69）。
// キーの表記の誤りは、その項目を捨てて誤りを返す。
func loadPopupKeys(specs []exthost.Spec, leader []editcmd.Key) (map[string][]popupKeyBinding, []error) {
	out := map[string][]popupKeyBinding{}
	var errs []error
	for _, s := range specs {
		m := s.Manifest
		for _, c := range m.Contributes.PopupKeys {
			ks, err := editcmd.ParseKeysLeader(c.Keys, leader)
			if err == nil && len(ks) == 0 {
				err = errors.New("empty key sequence")
			}
			if err != nil {
				errs = append(errs, fmt.Errorf("拡張機能 %s の popupKeys の %s のキー %q を読めない: %w", m.ID, c.ID, c.Keys, err))
				continue
			}
			b := popupKeyBinding{keys: ks, id: c.ID, selects: c.Action == ext.PopupKeySelect, children: c.Children, sync: c.Sync && c.Action == ""}
			if how, ok := strings.CutPrefix(string(c.Action), input.ViewChildPrefix); ok && c.Action.Known() {
				b.child = how
			}
			out[m.ID] = append(out[m.ID], b)
		}
	}
	return out, errs
}
