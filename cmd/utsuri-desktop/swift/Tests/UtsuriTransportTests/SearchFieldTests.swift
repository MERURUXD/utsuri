import Testing
@testable import UtsuriTransport

struct SearchFieldTests {
    @Test func compositionAndDuplicateActions() {
        var input = SearchSession()
        #expect(input.edit("qing", marked: true) == nil)
        #expect(input.committed == "")
        #expect(input.edit("青", marked: false) != nil)
        #expect(input.edit("青", marked: false) == nil)
        #expect(input.edit("", marked: false) != nil)
        #expect(input.committed == "")
    }

    @Test func routeResetAndReplacementInvalidateQueuedEdits() {
        var input = SearchSession()
        let first = input.attach()
        let edit = input.edit("雨", marked: false)
        input.reset("")
        #expect(edit != input.revision)
        let next = input.edit("雪", marked: false)
        let second = input.attach()
        #expect(second != first)
        #expect(next != input.revision)
        #expect(input.committed == "")
    }
}
