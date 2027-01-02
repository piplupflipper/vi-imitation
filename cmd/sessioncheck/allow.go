package main

// allowance は、残すことを許す 1 件と、その理由である。
type allowance struct {
	mix
	why string
}

// allowed は、受け手の移行の間、残すことを許すものの一覧である。メソッドと使うものの名前の順に並べる。
var allowed = []allowance{
	{
		mix{"completionJobDone", "Editor.resumeInput"},
		"直前の useClient で、対象の client を読み込んでいる。キーと待ちの組の移行で外す",
	},
	{
		mix{"editorExecute", "Editor.feedMapped"},
		"入口（editorExecuteRequest）が、直前の useClient で、対象の client を読み込んでいる。キーと待ちの組の移行で外す",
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
		mix{"layoutHelp", "Editor.reload"},
		"読むのは、編集の誤り（showError）と、大きすぎるバッファの知らせ（warnTooLarge）を出す先で、窓の中身には入らない。知らせの組の移行で外す",
	},
	{
		mix{"openKeyList", "Editor.newPopupBuffer"},
		"入口（helpAction）が、here で対象をそろえる。ポップアップと部品の組の移行で外す",
	},
	{
		mix{"openKeyList", "Editor.openFloat"},
		"入口（helpAction）が、here で対象をそろえる。ポップアップと部品の組の移行で外す",
	},
	{
		mix{"selectClosed", "Editor.finishSelectWait"},
		"渡した client を、続きの replayAnswered が、画面の状態を読む前に読み込む。キーと待ちの組の移行で外す",
	},
	{
		mix{"selectKeyRow", "Editor.closeFloat"},
		"入口が、here で対象をそろえるか（selectFloat）、useClient で読み込む（editorExecuteRequest）。ポップアップと部品の組の移行で外す",
	},
	{
		mix{"selectKeyRow", "Editor.feedRow"},
		"対象は、closeFloat と同じくそろっている。キーと待ちの組の移行で外す",
	},
	{
		mix{"sendSelectReplay", "Editor.closeSelected"},
		"入口（selectFloat）が、here で対象をそろえる。ポップアップと部品の組の移行で外す",
	},
	{
		mix{"sendSelectReplay", "Editor.finishSelectWait"},
		"渡した client を、続きの replayAnswered が、画面の状態を読む前に読み込む。キーと待ちの組の移行で外す",
	},
	{
		mix{"sendSelectReplay", "Editor.noteViewClient"},
		"入口（selectFloat）が、here で対象をそろえる。ポップアップと部品の組の移行で外す",
	},
	{
		mix{"sendSelectReplay", "Editor.notifyView"},
		"入口（selectFloat）が、here で対象をそろえる。ポップアップと部品の組の移行で外す",
	},
	{
		mix{"sendSelectReplay", "Editor.replayAnswered"},
		"渡した client を、画面の状態を読む前に読み込む。キーと待ちの組の移行で外す",
	},
	{
		mix{"showHelp", "Editor.newPopupBuffer"},
		"入口が、here で対象をそろえるか（helpAction、helpKey、selectedReplayRest）、useClient で読み込む（editorExecuteRequest、failWindowWait）。" +
			"ポップアップと部品の組の移行で外す",
	},
	{
		mix{"showHelp", "Editor.openFloat"},
		"対象は、newPopupBuffer と同じくそろっている。ポップアップと部品の組の移行で外す",
	},
	{
		mix{"snippetPaste", "Editor.handleResult"},
		"入口（handlePaste）が、here で対象をそろえる。キーと待ちの組の移行で外す",
	},
	{
		mix{"startHelpWait", "Editor.startWindowWait"},
		"入口（helpListAction）が、here で対象をそろえる。キーと待ちの組の移行で外す",
	},
	{
		mix{"startHelpWait", "Editor.syncChanges"},
		"読むのは、大きすぎるバッファの知らせを出す先（warnTooLarge）で、頼む内容には入らない。知らせの組の移行で外す",
	},
	{
		mix{"startSelectReplay", "Editor.finishSelectWait"},
		"使うのはタイマーの先で、渡した client を、続きの replayAnswered が、画面の状態を読む前に読み込む。キーと待ちの組の移行で外す",
	},
	{
		mix{"startSelectReplay", "Editor.startReplayWait"},
		"入口（finderKey と selectFloat）が、here で対象をそろえる。キーと待ちの組の移行で外す",
	},
}
