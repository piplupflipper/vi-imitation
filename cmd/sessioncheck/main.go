// Command sessioncheck は、internal/editor の、受け手が session のメソッドに、対象の client の混在が無いかを検査する。
//
// 使い方:
//
//	go run ./cmd/sessioncheck    # make session-check
//
// session は *Editor を埋め込むので、session のメソッドから、受け手が *Editor のメソッドも呼べる。
// 呼んだ先が、読み込んでいる client（Editor.view と、埋め込んだ Editor.viewFields）か、操作中の client（Editor.op）を読むと、
// session の対象の client との、2 つの対象が 1 つの処理に混ざる。両者が違えば、別の client の状態を読み書きするが、型の誤りにならない。
// この文書では、読み込んでいる client と操作中の client を、まとめて「読み込んでいる client」と書く。
//
// 検出するのは、次の 3 つである。呼び出しは何段でも辿る。
//
//   - session のメソッドが、読み込んでいる client を直に読む箇所と、読む関数を呼ぶ箇所。allowed に理由を書いたものは除く
//   - どの関数でも、Editor.on が返した session のメソッドが、対象の client を読み込む（useClient）前に、読み込んでいる client を読む関数へ
//     届く箇所。on は対象を読み込まないので、allowed にあるものも除かない
//   - Editor.on が返した session を、メソッドをその場で呼ぶほかのこと（変数に入れる、関数に渡す）に使う箇所
//
// 検出したものか、検出しなくなった allowed の項目があれば、標準エラー出力に出し、終了コード 1 で終わる。
//
// 直し方は、client に依存する値を求める処理なら、client を引数で受ける関数にし（Editor.workDirOf）、同じ名前の session のメソッドを足す。
// ほかの処理なら、呼んだ先の受け手も session に替える。残すときは、対象がそろう理由を付けて allowed に足す。
// on についてのものは、withView で対象を読み込んでから呼ぶ形に替える。
// 受け手の移行は allowed を減らす向きに進める。Editor から viewFields と view を外した後は、op を読む処理の検出だけが残る。
//
// withView と eachView に渡す関数の中は、対象を読み込んだ後に動くので調べない。ただし、withView に nil を渡す呼び出しは、何も読み込まないので、
// 読み込んでいる client を読むものに数える。渡す関数の中から goroutine、タイマー、チャネルへ渡す関数も、元の client へ戻った後に動くので調べる。
//
// 次のものは辿れないので、検出しない。受け手を session に替えるときに、呼び出しの先を読んで確かめる。
//
//   - command.State がキーを解釈する間に呼び戻す関数（KeyHook、Navigator など）と、ほかのインターフェースを通す呼び出し
//   - フィールドか変数に入れた関数の値の呼び出し。関数の値を作る関数が、その本体を使うものとして数える
//   - フィールドに入れて後から呼ぶ関数が、作ったときの session を使い続けること
//   - 値が nil の変数を withView に渡すこと
//   - eachView に渡す関数の中で、外側の session を使うこと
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
	if report(os.Stderr, check(src), checkOn(src), allowed) > 0 {
		os.Exit(1)
	}
}

// report は、session のメソッドについて検出したもの got と、許す一覧 allow の違いと、on について検出したもの onUses を w に出し、その件数を返す。
func report(w io.Writer, got []found, onUses []string, allow []allowance) int {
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
	for _, s := range onUses {
		n++
		_, _ = fmt.Fprintln(w, s)
	}
	if n > 0 {
		_, _ = fmt.Fprintln(w, "直し方は go doc ./cmd/sessioncheck で読む")
	}
	return n
}
