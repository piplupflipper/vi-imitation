// Command sessioncheck は、internal/editor の、受け手が session のメソッドに、対象の client の混在が無いかを検査する。
//
// 使い方:
//
//	go run ./cmd/sessioncheck    # make session-check
//
// session は *Editor を埋め込むので、session のメソッドから、受け手が *Editor のメソッドも呼べる。
// 呼んだ先が、読み込んでいる client（Editor.view と、埋め込んだ Editor.viewFields）を読むと、session の対象の client と、
// 読み込んでいる client の、2 つの対象が 1 つの処理に混ざる。両者が違えば、別の client の状態を読み書きするが、型の誤りにならない。
//
// 検出するのは、session のメソッドが、読み込んでいる client を直に読む箇所と、読む関数を呼ぶ箇所である。呼び出しは何段でも辿る。
// 検出したものが allowed に無いか、allowed の項目が検出したものに無ければ、標準エラー出力に出し、終了コード 1 で終わる。
//
// 直し方は、client に依存する値を求める処理なら、client を引数で受ける関数にし（Editor.workDirOf）、同じ名前の session のメソッドを足す。
// ほかの処理なら、呼んだ先の受け手も session に替える。残すときは、対象がそろう理由を付けて allowed に足す。
// 受け手の移行は allowed を減らす向きに進め、Editor から viewFields と view を外したら、この検査も消す。
//
// 次の呼び出しは辿れないので、検出しない。
//
//   - command.State がキーを解釈する間に呼び戻す関数（KeyHook、Navigator など）と、ほかのインターフェースを通す呼び出し
//   - フィールドか変数に入れた関数の値の呼び出し。関数の値を作る関数が、その本体を使うものとして数える
//
// withView と eachView に渡す関数の中は、対象を読み込んだ後に動くので調べない。
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
)

// target は、検査するパッケージである。
const target = "./internal/editor"

func main() {
	root := flag.String("root", ".", "リポジトリのルート")
	flag.Parse()
	src, err := load(*root, target)
	if err != nil {
		fmt.Fprintln(os.Stderr, "sessioncheck:", err)
		os.Exit(1)
	}
	if report(os.Stderr, check(src), allowed) > 0 {
		os.Exit(1)
	}
}

// report は、検出したもの got と、許す一覧 allow の違いを w に出し、その件数を返す。
func report(w io.Writer, got []found, allow []allowance) int {
	rest := map[mix]bool{}
	for _, a := range allow {
		rest[a.mix] = true
	}
	n := 0
	for _, g := range got {
		if rest[g.mix] {
			delete(rest, g.mix)
			continue
		}
		n++
		_, _ = fmt.Fprintf(w, "session.%s が、読み込んでいる client に依存する %s を使う: %s\n", g.method, g.uses, g.path)
	}
	for _, a := range allow {
		if rest[a.mix] {
			n++
			_, _ = fmt.Fprintf(w, "session.%s は %s を使わなくなった: cmd/sessioncheck/allow.go の allowed から消す\n", a.method, a.uses)
		}
	}
	if n > 0 {
		_, _ = fmt.Fprintln(w, "直し方は go doc ./cmd/sessioncheck で読む")
	}
	return n
}
