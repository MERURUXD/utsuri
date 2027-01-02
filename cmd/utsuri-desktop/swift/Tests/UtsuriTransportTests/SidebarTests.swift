import Foundation
import Testing
@testable import UtsuriTransport

struct SidebarTests {
    @Test func sourceListPaddingDoesNotShiftOrClipRows() {
        let host = NSRect(x: 0, y: 58, width: 200, height: 260)
        for inset: CGFloat in [0, 10, 12] {
            let table = SidebarRows.tableFrame(in: host, topInset: inset)
            let first = table.minY + inset
            #expect(first + 20 == 78)
            #expect(first + 5 * 40 + 20 + 40 == host.maxY)
        }
    }

    @Test func settingsAndInsetCellsShareColumns() {
        let settings = SidebarRows.columns(inset: 0)
        for inset: CGFloat in [10, 12, 16] {
            let cell = SidebarRows.columns(inset: inset)
            #expect(cell.iconCenter + inset == settings.iconCenter)
            #expect(cell.labelStart + inset == settings.labelStart)
        }
    }

    @Test func sectionGapIsNeverAnAction() {
        #expect(SidebarRows.item(3) == nil)
        #expect(SidebarRows.item(-1) == nil)
        #expect(SidebarRows.item(7) == nil)
        #expect(SidebarRows.row(-1) == nil)
        #expect(SidebarRows.row(6) == nil)
    }

    @Test func navigationMatchesGoOrder() {
        #expect(SidebarRows.items.map { $0.0 } == ["首页", "放送日历", "探索", "追番", "观看历史", "下载"])
        for (item, row) in [0, 1, 2, 4, 5, 6].enumerated() {
            #expect(SidebarRows.item(row) == item)
            #expect(SidebarRows.row(item) == row)
        }
    }
}
