import Foundation
import Testing
@testable import UtsuriTransport

@Suite(.serialized)
struct DandanplayTests {
    @Test func releaseDuringPromptDiscardsLateResultsAndSerializesRetries() throws {
        let entered = DispatchSemaphore(value: 0)
        let dismiss = DispatchSemaphore(value: 0)
        let second = DispatchSemaphore(value: 0)
        defer { dismiss.signal() }
        var first: DandanplayRead? = DandanplayRead {
            entered.signal()
            dismiss.wait()
            return .item(Data([1]))
        }
        weak var pending = first
        try #require(entered.wait(timeout: .now() + 3) == .success)
        var byte: UInt8 = 0
        #expect(first?.wait(&byte, 1) == -4)
        first = nil
        #expect(pending == nil)
        let canceled = Unmanaged.passRetained(DandanplayRead {
            Issue.record("a canceled retry opened a new prompt")
            return .failure(-2)
        }).toOpaque()
        releaseDandanplayRead(canceled)
        let retry = Unmanaged.passRetained(DandanplayRead {
            second.signal()
            return .item(Data([2]))
        }).toOpaque()
        defer { releaseDandanplayRead(retry) }
        #expect(waitDandanplayRead(retry, &byte, 1) == -4)
        #expect(second.wait(timeout: .now()) == .timedOut)
        #expect(byte == 0)
        dismiss.signal()
        try #require(second.wait(timeout: .now() + 3) == .success)
        #expect(waitDandanplayRead(retry, &byte, 1) == 1)
        #expect(byte == 2)
    }

    @Test func neverCopiesOversizedData() {
        let read = DandanplayRead { .item(Data([1, 2])) }
        var byte: UInt8 = 0
        var code: Int32 = -4
        for _ in 0..<40 where code == -4 {
            code = read.wait(&byte, 1)
        }
        #expect(code == -3)
        #expect(byte == 0)
    }
}
