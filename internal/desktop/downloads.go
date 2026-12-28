package desktop

import "github.com/egoist/mygo/ui"

// downloadsPage says how episodes get into the library, as Utsuri does not
// fetch any itself.
func (d *desk) downloadsPage() {
	type state struct{ known, roots, busy bool }
	ui.DynamicOn(func() state {
		v := d.shelf.Get()
		return state{v != nil, v != nil && len(v.roots) > 0, d.scan.Get() != nil}
	}, func(st state) {
		switch {
		case !st.known:
		case !st.roots:
			d.blankPage(blank{duo(duoDownload, 48), "暂不支持下载", "添加已有番剧的文件夹即可观看", func() {
				accentButton("添加文件夹", iconPlus, func() { d.addFolder(d.PickFolder()) })
			}})
		default:
			d.blankPage(blank{duo(duoDownload, 48), "暂不支持下载", "把番剧放进媒体库文件夹，再重新扫描", func() {
				accentButton("重新扫描", iconRefresh, d.rescan).Disabled(st.busy)
				plainButton("管理文件夹", iconFolders, func() { d.open(route{page: pageFolders}) })
			}})
		}
	})
}
