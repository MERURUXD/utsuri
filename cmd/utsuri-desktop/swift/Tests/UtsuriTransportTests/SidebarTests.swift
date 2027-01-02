import AppKit
import Testing
@testable import UtsuriTransport

struct SidebarTests {
    @Test @MainActor func focusedListHighlightsOnlyTheSelectedRow() throws {
        _ = NSApplication.shared
        let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 200, height: 260),
                              styleMask: .titled, backing: .buffered, defer: true)
        let handle = sidebarCreate(Unmanaged.passUnretained(window).toOpaque()) { _, _ in }
        let host = Unmanaged<NSView>.fromOpaque(handle).takeUnretainedValue()
        window.contentView = host
        sidebarDisplay(handle, 0, 0, 1, false, 0x007aff)
        let table = try #require(host.subviews.compactMap { $0 as? NSTableView }.first)
        #expect(window.makeFirstResponder(table))
        #expect(window.firstResponder === table)
        #expect(table.focusRingType == .none)
        #expect(table.selectedRow == 0)
        let down = String(UnicodeScalar(NSDownArrowFunctionKey)!)
        let event = try #require(NSEvent.keyEvent(with: .keyDown, location: .zero,
            modifierFlags: [.function, .numericPad], timestamp: 0, windowNumber: window.windowNumber,
            context: nil, characters: down, charactersIgnoringModifiers: down, isARepeat: false, keyCode: 125))
        table.keyDown(with: event)
        #expect(table.selectedRow == 1)
    }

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
