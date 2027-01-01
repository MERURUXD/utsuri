import AppKit
import Testing
@testable import UtsuriTransport

@Suite(.serialized)
@MainActor
struct YearPickerTests {
    @Test func gridTracksYearAndFitsAnIncompleteRow() throws {
        _ = NSApplication.shared
        var chosen: [Int] = []
        let grid = YearGrid(years: 2000...2028, selected: 2016) { chosen.append($0) }
        let bounds = grid.view.bounds
        #expect(grid.buttons.map(\.tag) == Array((2000...2028).reversed()))
        #expect(grid.buttons.filter { $0.state == .on }.map(\.tag) == [2016])
        #expect(grid.initialButton?.tag == 2016)
        #expect(bounds.width <= 280 && bounds.height <= 270)
        #expect(grid.buttons.allSatisfy { bounds.contains($0.frame) })
        #expect(Set(grid.buttons.map { $0.frame.minX }).count == 4)
        for (i, button) in grid.buttons.enumerated() {
            #expect(grid.buttons.prefix(i).allSatisfy { !$0.frame.intersects(button.frame) })
        }
        let oldest = try #require(grid.buttons.last)
        oldest.performClick(nil)
        #expect(chosen == [2000])
    }

    @Test func searchDoesNotPreselectAYear() {
        _ = NSApplication.shared
        var chosen: Int?
        let grid = YearGrid(years: 2000...2027, selected: 0) { chosen = $0 }
        _ = grid.view
        #expect(grid.buttons.allSatisfy { $0.state == .off })
        #expect(grid.initialButton?.tag == 2027)
        grid.cancelOperation(nil)
        #expect(chosen == 0)
    }
}
