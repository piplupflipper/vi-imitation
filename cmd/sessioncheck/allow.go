package main

// allowance は、残すことを許す 1 件と、その理由である。
type allowance struct {
	mix
	why string
}

// allowed は、受け手の移行の間、残すことを許すものの一覧である。メソッドと使うものの名前の順に並べる。
var allowed = []allowance{
	{
		mix{"completionExtArgs", "Editor.helpWordList"},
		"読むのは、どの client も同じ設定から作るキーマップと、設定の項目の説明に書く今の値（helpOptionValue。カーソルのあるタブのもの）である。" +
			"補完が使うのは語と種類だけで、値は結果に入らない。ヘルプと一覧の組の移行で外す",
	},
	{
		mix{"completionJobDone", "Editor.resumeInput"},
		"直前の useClient で、対象の client を読み込んでいる。キーと待ちの組の移行で外す",
	},
	{
		mix{"finishResolveWait", "Editor.resumeInput"},
		"直前の useClient で、対象の client を読み込んでいる。キーと待ちの組の移行で外す",
	},
	{
		mix{"insertCandidate", "Editor.handleResult"},
		"入口が、here で対象をそろえるか（キーの処理）、useClient で読み込む（finishResolveWait）。キーと待ちの組の移行で外す",
	},
	{
		mix{"insertCandidate", "Editor.syncChanges"},
		"読むのは、大きすぎるバッファの知らせを出す先（warnTooLarge）である。対象は handleResult と同じくそろっている。知らせの組の移行で外す",
	},
	{
		mix{"keepsHitEnter", "Editor.keepsHitEnterOn"},
		"読むのは、取り下げた問いを知らせる先（noteWithdrawn）で、問いを出した client も操作中の client も無いときだけである",
	},
	{
		mix{"snippetPaste", "Editor.handleResult"},
		"入口（handlePaste）が、here で対象をそろえる。キーと待ちの組の移行で外す",
	},
}
