; 折りたたみのクエリ（foldquery.go、FR-511）。このリポジトリで書いたものである。
; tree-sitter-html v0.23.2 のノードの名前に合わせた。

; 要素（開始タグから終了タグまで。終了タグの無い要素と、属性を複数行に書いた要素も含む）
(element) @fold

; <script> と <style> は、文法が要素と別のノードにする
(script_element) @fold
(style_element) @fold
