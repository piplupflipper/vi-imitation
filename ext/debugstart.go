package ext

import (
	"encoding/json"
	"errors"
)

// 拡張機能が構成を渡してデバッグを始めるリクエスト（API 0.56.0 で足した。#1137。FR-529。基本設計 5.3 の
// 「構成を渡すデバッグの開始のリクエスト」）。
//
// 拡張機能は debug/start（拡張機能 → 本体）で、ファイルの種類と構成を渡す。本体は、構成の形を確かめた後、本体の操作
// debug.continue（OpDebugContinue）の提供者（標準では DAP の拡張機能）へ、debug/run（本体 → 拡張機能）で中継し、提供者の結果を
// debug/start の結果として返す。
//
//   - 構成の値は、書いてあるとおりに使う。文字列の中の ${…} は展開せず、そのままアダプターへ渡す
//   - アダプターは、構成の type で、利用者の設定から選ぶ。アダプターの起動の方法は、このリクエストでは指定できない
//   - 始めた構成は、debug.runLast と debug.restart が使う前回の構成になる
//   - 前のデバッグの対象が終わり、アダプターの後始末を待っている間に受けたら、後始末の後に始める（debug.continue と同じ）
//   - 結果の OK は、始める依頼を受け付けたことを表す。最初の停止は待たない。受け付けた後の失敗（アダプターを起動できないなど）は、
//     debug.continue と同じくメッセージの行で利用者に知らせ、呼んだ拡張機能には知らせない
//   - 断るとき（提供者が無い、デバッグが既に始まっている、始める準備の途中、type のアダプターが設定に無い、構成の形が違う、
//     扱えない項目がある、提供者が debug/run に対応していない）は、誤りの応答でなく、OK を false にした結果と理由（Reason）で返す。
//     理由には、構成の名前と項目の名前のほかに、構成の中の値（環境変数など）を入れない
//   - 止まった位置とデバッグのペインは、呼んだ拡張機能へ最後に問い合わせた client（一覧の項目を選んだなら、一覧を開いた client）に出す
//
// 古い本体（0.55.0 まで）は debug/start に MethodNotFound の誤りで答え、debug/run を送らない。
// 使う拡張機能は、InitializeParams.APIVersion を VersionLess で "0.56.0" と比べるか、誤りの応答を見る。
// 0.55.0 までの ext/server で作った提供者は debug/run に MethodNotFound の誤りで答え、本体はそれを OK が false の結果にして返す。

// MethodDebugStart は、拡張機能から本体へのリクエストである。params は DebugStartParams、result は DebugStartResult。
// 拡張機能が、構成を 1 つ渡してデバッグを始める（API 0.56.0 で足した。#1137。FR-529）。
// 本体は、構成の形を確かめた後、ファイルの種類で debug.continue の提供者を選び、debug/run で中継する。
// 提供者が無いか、構成の形が違えば、提供者へ送らずに OK を false にした結果と理由を返す。
// OK は、始める依頼を受け付けたことを表し、最初の停止は待たない。受け付けた後の失敗は、メッセージの行で利用者に知らせる。
const MethodDebugStart = "debug/start"

// MethodDebugRun は、本体から拡張機能へのリクエストである。params は DebugStartParams、result は DebugStartResult。
// 本体が、拡張機能から受けた debug/start を、debug.continue を provides で名乗った提供者へ中継する（API 0.56.0 で足した。#1137。FR-529）。
// 提供者は、始められるかだけを確かめて答え、アダプターの起動と最初の停止を待たない。
const MethodDebugRun = "debug/run"

// DebugStartParams は、debug/start と debug/run の params である。
type DebugStartParams struct {
	// FileType は、提供者を選ぶためのファイルの種類（python など）である。省くと、ファイルの種類の決まらないバッファと同じ選び方をする。
	FileType string `json:"fileType,omitempty"`
	// Configuration は、構成の JSON のオブジェクトである。設定の configurations の項目と同じ形で、name、type、request と、
	// アダプターへ渡す引数を同じ階層に書く。name と type は空でない文字列、request は launch か attach にする。
	// 値は書いてあるとおりに使い、文字列の中の ${…} を展開しない。
	Configuration json.RawMessage `json:"configuration"`
}

// Check は、Configuration が JSON のオブジェクトで、name と type が空でない文字列、request が launch か attach かを確かめ、
// 最初に見つけた誤りを返す。本体と提供者は、誤りの応答でなく OK を false にした結果の Reason にこの誤りの文を入れる（MethodDebugStart の doc）。
// 誤りの文には、構成の中の値を入れない。type のアダプターがあるかと、扱えない項目があるかは見ない（提供者が確かめる）。
// exthost が誤りの応答で断らないよう、Validate とは名付けない。
func (p DebugStartParams) Check() error {
	var c map[string]json.RawMessage
	if err := json.Unmarshal(p.Configuration, &c); err != nil || c == nil {
		// encoding/json の誤りの文は、構成の中の文字を含みうるので入れない。
		return errors.New("configuration が JSON のオブジェクトでない")
	}
	str := func(key string) string {
		var s string
		if json.Unmarshal(c[key], &s) != nil {
			return ""
		}
		return s
	}
	for _, key := range []string{"name", "type"} {
		if str(key) == "" {
			return errors.New("configuration の " + key + " が空でない文字列でない")
		}
	}
	if r := str("request"); r != "launch" && r != "attach" {
		return errors.New("configuration の request が launch か attach でない")
	}
	return nil
}

// DebugStartResult は、debug/start と debug/run の result である。
type DebugStartResult struct {
	// OK は、始める依頼を受け付けたかである。デバッグ対象が動き出したことは表さない。
	OK bool `json:"ok"`
	// Reason は、OK が false のときの理由である。利用者に見せてよい文である。
	Reason string `json:"reason,omitempty"`
}
