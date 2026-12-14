package editor

import "strings"

// shebangFileTypes は、1 行目の #!（shebang）のインタプリタの名前（末尾の版の数字を除いたもの）から、ファイルの種類への対応である。
// 種類の名前は Neovim 0.12.5 の判定に合わせた（2026-12-14 に、:e の後の 'filetype' で確かめた）。
// Neovim が conf にするもののうち、書かれている言語が決まる deno と bun だけを足した。uv は引数で決まるので、shebangFileType で扱う。
var shebangFileTypes = map[string]string{
	"sh": "sh", "bash": "sh", "dash": "sh", "ksh": "sh", "zsh": "zsh", "fish": "fish",
	"python": "python", "node": "javascript", "deno": "typescript", "bun": "typescript",
	"lua": "lua", "luajit": "lua", "ruby": "ruby", "perl": "perl",
}

// shebangMaxBytes は、1 行目のうちインタプリタを探す範囲の上限（仮）である。改行の無い巨大なファイルで、開くたびに行の全体を走査しないようにする。
// Linux のカーネルが読む範囲（256 バイト）より十分に長い。
const shebangMaxBytes = 4096

// shebangBlanks は、shebang の語の区切りである。行末の CR（改行が CRLF のファイル）も区切りとして捨てる。
const shebangBlanks = " \t\r"

// shebangFileType は、ファイルの 1 行目 line（改行を含まない）の shebang からファイルの種類を決める。
// shebang でないか、インタプリタが表（shebangFileTypes）に無ければ空を返す（Neovim は conf にするが、写さない）。
//
//   - 先頭の BOM と、#! の後の空白は読み飛ばす（Neovim と同じ）
//   - インタプリタはパスの最後の要素で、末尾の版（python3.12 の 3.12）を除いて表を引く
//   - env なら、オプションと 名前=値 を飛ばした次の語をインタプリタとする（envCommand）
//   - uv は、サブコマンドが run のときだけ python とする
//
// req: FR-406
func shebangFileType(line string) string {
	s, ok := strings.CutPrefix(strings.TrimPrefix(line, "\xef\xbb\xbf"), "#!")
	if !ok {
		return ""
	}
	if len(s) > shebangMaxBytes {
		// 途中で切れた語を別の名前と読み違えないように、最後の区切りまでにする。
		s = s[:strings.LastIndexAny(s[:shebangMaxBytes], shebangBlanks)+1]
	}
	word, rest := cutShebangWord(s)
	name := interpreterName(word)
	if name == "env" {
		word, rest = cutShebangWord(envCommand(rest))
		name = interpreterName(word)
	}
	if name == "uv" {
		word, rest = cutShebangWord(rest)
		for strings.HasPrefix(word, "-") {
			word, rest = cutShebangWord(rest)
		}
		if word == "run" {
			return "python"
		}
		return ""
	}
	return shebangFileTypes[name]
}

// cutShebangWord は、s の最初の語と、その後の残りを返す。語が無ければ word は空である。
func cutShebangWord(s string) (word, rest string) {
	s = strings.TrimLeft(s, shebangBlanks)
	if i := strings.IndexAny(s, shebangBlanks); i >= 0 {
		return s[:i], s[i:]
	}
	return s, ""
}

// interpreterName は、インタプリタの語 word のパスの最後の要素から、末尾の版の数字と、その区切りの . と - を除いて返す。
func interpreterName(word string) string {
	return strings.TrimRight(word[strings.LastIndexByte(word, '/')+1:], "0123456789.-")
}

// envCommand は、env の引数 s のうち、env が起動するコマンドの語から後ろを返す。コマンドが無ければ空を返す。
// オプションは GNU coreutils と macOS の env のもので、値を次の語に取るもの（-u 名前 など）は値も飛ばす。
// -S（--split-string）は、値をつないで書いたもの（-Spython3）も読み、値の中のオプションと 名前=値 も同じく飛ばす。値の中の引用符は解さない。
func envCommand(s string) string {
next:
	for {
		s = strings.TrimLeft(s, shebangBlanks)
		word, rest := cutShebangWord(s)
		const split = "--split-string="
		switch {
		case strings.HasPrefix(word, split):
			s = s[len(split):]
		case word == "--unset", word == "--chdir", word == "--argv0":
			_, s = cutShebangWord(rest)
		case strings.HasPrefix(word, "--"):
			s = rest
		case strings.HasPrefix(word, "-"):
			// 1 文字のオプションは -iS のようにつないで書ける。
			for i := 1; i < len(word); i++ {
				switch word[i] {
				case 'S':
					s = s[i+1:]
					continue next
				case 'u', 'C', 'a', 'P':
					if i == len(word)-1 {
						_, rest = cutShebangWord(rest)
					}
					s = rest
					continue next
				}
			}
			s = rest
		case strings.Contains(word, "="):
			s = rest
		default:
			return s
		}
	}
}
