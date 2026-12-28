; 折りたたみのクエリ（foldquery.go、FR-511）。このリポジトリで書いたものである。
; tree-sitter-make v1.1.1 のノードの名前に合わせた。define と ifeq は、構文木の形で範囲になる（block.go）。

; ルール（ターゲットの行からレシピの最後の行まで）
(rule) @fold
