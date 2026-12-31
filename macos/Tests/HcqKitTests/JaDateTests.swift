import Foundation
import Testing
@testable import HcqKit

@Suite struct JaDateTests {
    private let tokyo = TimeZone(identifier: "Asia/Tokyo")!
    private let utc = TimeZone(identifier: "UTC")!
    /// 2026-11-12 09:05:07 JST
    private let d = Date(timeIntervalSince1970: 1_794_441_907)

    // ブラウザの toLocaleString("ja-JP") と同じ。月・日・時は 0 を付けず、分と秒は 2 桁
    @Test func dateTimeMatchesLocaleString() {
        #expect(JaDate.string(d, timeZone: tokyo) == "2026/11/12 9:05:07")
        #expect(JaDate.string(d, timeZone: utc) == "2026/11/12 0:05:07")
        #expect(JaDate.string(d.addingTimeInterval(12 * 3600), timeZone: tokyo) == "2026/11/12 21:05:07")
    }

    @Test func timeMatchesLocaleTimeString() {
        #expect(JaDate.time(d, timeZone: tokyo) == "9:05:07")
        #expect(JaDate.time(d, timeZone: utc) == "0:05:07")
    }
}
