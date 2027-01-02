package input

import (
	"fmt"
	"slices"

	"github.com/piplupflipper/vi-imitation/internal/editcmd"
)

// Action は、設定の keymap の右辺に ID で書ける本体の操作の 1 件である（FR-126）。
// ID は公開のインターフェイスで、名前を変えると利用者の設定が壊れる（builtinMotions などの表の doc）。
type Action struct {
	// ID は、操作の ID である（line-start、insert.delete-char、hover など）。
	ID string
	// Kind は、操作の種類である。
	Kind BindingKind
	// Modes は、操作を割り当てられるモードの集合である。操作の表（editcmd.Table）にある操作では、宣言のモードである。
	// ほかの操作では、既定のキーの表で、その ID の行が有効なモードを合わせたものである。
	Modes MapMode
	// Provider は、提供者（LSP と DAP の拡張機能）へ振り分ける操作であるかを表す（ProviderExtension）。
	Provider bool
	// Description は、操作の説明文である。操作の表にある操作では宣言の説明文、ほかの操作では、既定のキーの表の最初の行の説明文である。
	Description string

	args    editcmd.CharArgs
	next    editcmd.Mode
	line    string // Binding.LineDescription に入れる説明文
	cmdline string // providerSpec.cmdline
}

// Actions は、設定の keymap の右辺に書ける本体の操作を、ID の一覧の順（本体の操作の表の順、提供者へ振り分ける操作の表の順）に返す。
// 同じ ID の行（0 と <Home> の line-start、d とビジュアルモードの x の delete など。同じ操作を複数のキーに載せたもの）は 1 件にまとめる。
// ID は種類をまたいで一意である（TestActionIDUnique。#257 のレビューの必須 1 で、操作の ~ を toggle-case-char に分けた）。
// ただし debug.evaluate と debug.watch は、ノーマルモードの操作とビジュアルモードのオペレーターの 2 件になる（モードは重ならない。#814）。
// キーの一覧の操作（KeyListPrefix で始まる ID）は、接頭辞ごとに作るので含めない。
// ops は操作の表で、DefaultKeymap に渡すものと同じである。
//
// req: FR-126
func Actions(ops *editcmd.Table) []Action {
	return tableActions(builtinTables, ops, providerKeys, previewKeys, viewChildKeys)
}

// tableActions は、既定のキーの表 tables と providers の行の操作を、行の順に、ID と種類ごとに 1 件にまとめて返す（Actions）。
func tableActions(tables []keyTable, ops *editcmd.Table, providers ...[]providerSpec) []Action {
	var out []Action
	index := map[string]int{} // ID と種類から out の添字へ
	add := func(a Action) {
		key := fmt.Sprintf("%s\x00%d", a.ID, a.Kind)
		if i, ok := index[key]; ok {
			out[i].Modes |= a.Modes
			return
		}
		index[key] = len(out)
		out = append(out, a)
	}
	for _, t := range tables {
		for _, row := range t.specs {
			op := row.resolve(t.kind, ops).op
			add(Action{ID: op.ID, Kind: op.Kind, Modes: op.Modes, Description: op.Description, args: op.Args, next: op.NextMode, line: op.LineDescription})
		}
	}
	for _, ss := range providers {
		for _, s := range ss {
			modes := s.modes
			if modes == 0 {
				modes = defaultModes[s.kind]
			}
			add(Action{ID: s.id, Kind: s.kind, Modes: modes, Provider: true, Description: s.desc, line: s.line, cmdline: s.cmdline})
		}
	}
	return out
}

// UserBinding は、設定の keymap のモード mode（MapNormal、MapVisual、MapInsert のどれか 1 つ）の、左辺が keys で右辺が
// { "action": id } の割り当てを、操作の表への登録（Keymap.Override に渡す値）にする（FR-126）。
//
// id は、操作の表 ops で引いた Actions の ID である。
// 次の場合はエラーを返す。
//   - id が本体の操作の ID でない（拡張機能が宣言したコマンドの ID は書けない。キーマップは拡張機能の起動を待たずに効くため。FR-41）
//   - id の操作が mode で使えない（ノーマルモードのモーションをインサートモードに、インサートモードの操作をノーマルモードに割り当てたなど）
//   - keys が Keymap.Bind の規則に反する（回数などとして先に読まれるキーで始まる、インサートモードで 1 つのキーでないなど）
//
// ノーマルモードに割り当てたモーションは、オペレーターの後（MapOperatorPending）には効かない（Vim の nmap と同じ。
// 設定の keymap の右辺をキーの列で書いた割り当ても、オペレーターの後では展開しない）。
//
// 新しい名前を受け取る rename は、既定のキー <leader>ln と同じく、コマンドラインに :rename と現在の名前を入れて止まる操作にする（FR-520）。
//
// req: FR-126, FR-520
func UserBinding(ops *editcmd.Table, mode MapMode, keys []editcmd.Key, id string) (Binding, error) {
	return userBinding(Actions(ops), mode, keys, id)
}

// userBinding は、actions から操作を引く UserBinding である。
func userBinding(actions []Action, mode MapMode, keys []editcmd.Key, id string) (Binding, error) {
	if mode != MapNormal && mode != MapVisual && mode != MapInsert {
		return Binding{}, fmt.Errorf("操作を割り当てられないモードである: %04b", mode)
	}
	found := false
	for _, a := range actions {
		if a.ID != id {
			continue
		}
		found = true
		if a.Modes&mode == 0 {
			continue
		}
		b := Binding{
			Kind: a.Kind, Modes: mode, Keys: slices.Clone(keys), Ref: editcmd.Ref{ID: a.ID},
			Args: a.args, NextMode: a.next, Description: a.Description, LineDescription: a.line, User: true,
		}
		if a.Provider {
			b.Ref.Extension = ProviderExtension
		}
		if a.cmdline != "" {
			b.setCommandLine(a.cmdline)
		}
		if err := normalizeBinding(&b); err != nil {
			return Binding{}, err
		}
		return b, nil
	}
	if !found {
		return Binding{}, fmt.Errorf("未知の操作の ID %q", id)
	}
	return Binding{}, fmt.Errorf("操作 %q は %s モードでは使えない", id, ModeName(mode))
}

// ModeName は、mode（1 つのモード）の、設定の keymap のモードの名前（normal、visual、insert）を返す。
// オペレーターの後は設定のモードに無いので operatorPending を返す。
func ModeName(mode MapMode) string {
	switch mode {
	case MapNormal:
		return "normal"
	case MapVisual:
		return "visual"
	case MapInsert:
		return "insert"
	case MapOperatorPending:
		return "operatorPending"
	}
	return fmt.Sprintf("MapMode(%04b)", mode)
}

// InsertAction は、インサートモードのキー k に割り当てた操作を返す（FR-127）。割り当てが無ければ ok は false である。
// internal/command の State.insertKey が、文字、<CR>、<Tab>、<Esc> の他のキーで呼ぶ（InsertTableKey）。
// 解釈の途中の状態は持たず、読みも変えない。
//
// req: FR-127
func (p *Parser) InsertAction(k editcmd.Key) (editcmd.Ref, bool) {
	b, ok := p.km.Lookup(MapInsert, []editcmd.Key{k})
	if !ok {
		return editcmd.Ref{}, false
	}
	return b.Ref, true
}
