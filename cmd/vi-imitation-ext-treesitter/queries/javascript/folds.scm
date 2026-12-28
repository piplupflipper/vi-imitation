; 折りたたみのクエリ（foldquery.go、FR-511）。このリポジトリで書いたものである。
; tree-sitter-javascript v0.25.0 のノードの名前に合わせた。関数やオブジェクトは、構文木の形で範囲になる（block.go）。

; JSX の要素（<></> を含む）と、<Foo /> の形の要素
(jsx_element) @fold
(jsx_self_closing_element) @fold
