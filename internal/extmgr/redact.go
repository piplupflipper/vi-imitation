package extmgr

import (
	"net/url"
	"regexp"
	"strings"
)

// RedactURL は、取得元 repo を画面とログに出せる形にして返す。URL に埋めた利用者の情報（"://" の後の、ユーザー名、パスワード、トークン）を
// "@" ごと除く。git に渡す引数と、ロックファイルなどに保存する値には使わない。
//
//   - 除く範囲は、権限部（"://" の後の、"/"、"?"、"#" の手前まで）の最後の "@" までである。
//     URL として読めなくても（パスワードに "%" がそのまま入っているときなど）除く
//   - 権限部に "@" が無く、ホスト名とポートとしても読めないときは、パスワードに "/" などがそのまま入っているとみなし、
//     "://" の後の最後の "@" まで除く
//   - URL のパスに別の URL が入っているとき（中継するサーバーの "https://proxy.example/https://token@host/..."）は、それにも同じことをする
//   - 絶対パス、"git@host:path" の形、パスの側にだけ "@" のある URL（"https://host/a@b.git"）は、そのまま返す
//
// 利用者の情報に "/"（"?" と "#" も同じ）をそのまま書いた URL のうち、次の 3 つの形では、"/" の後ろの部分が残る。
// "/" の手前（利用者の情報を除いた後のものを含む）がホスト名とポートとして読め、パスに "@" のある URL と区別できないためである。
//
//   - "https://user:a@b/c@host": "/" の手前に別の "@" がある。"https://b/c@host" を返す
//   - "https://a/b@host": トークンだけで、":" が無い。そのまま返す
//   - "https://user:12/c@host": ":" と "/" の間が数字だけである。そのまま返す
//
// どの形も、git が URL を読み違えて取得に必ず失敗する。git 自身も "Could not resolve host: b" のように値の一部を出すので、
// ここで除いても塞ぎ切れない。"/" を "%2F"、"@" を "%40" と書けば、取得でき、残らない。
//
// req: FR-401
func RedactURL(repo string) string {
	var out strings.Builder
	for {
		i := strings.Index(repo, "://")
		if i < 0 {
			out.WriteString(repo)
			return out.String()
		}
		out.WriteString(repo[:i+3])
		repo = repo[i+3:]
		authority := repo
		if end := strings.IndexAny(repo, "/?#"); end >= 0 {
			authority = repo[:end]
		}
		at := strings.LastIndexByte(authority, '@')
		if at < 0 {
			if _, err := url.Parse("http://" + authority); err != nil {
				at = strings.LastIndexByte(repo, '@')
			}
		}
		repo = repo[at+1:]
	}
}

// urlInText は、文章の中の URL と、それに続く空白までの文字である。
var urlInText = regexp.MustCompile(`\S+://\S+`)

// redactText は、文章 s（git の出力など）の中の URL に RedactURL を当てて返す。
// git は、たいていの知らせで利用者の情報を除いて URL を出すが、URL として読めないものはそのまま出し、
// 認証を断られるとユーザー名を付けた URL を出す（2026-12-12 に git 2.53.0 で確かめた）。
func redactText(s string) string {
	return urlInText.ReplaceAllStringFunc(s, RedactURL)
}

// redactArgs は、git の引数の列を、誤りの文言に並べる形にして返す。
func redactArgs(args []string) string {
	out := make([]string, len(args))
	for i, a := range args {
		out[i] = RedactURL(a)
	}
	return strings.Join(out, " ")
}
