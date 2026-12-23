import Foundation
import Testing
@testable import HcqKit

@Suite(.timeLimit(.minutes(1))) struct GoTimeTests {
    @Test func offsetAndZuluAreSameInstant() throws {
        let a = try #require(GoTime.parse("2026-11-12T09:00:00+09:00"))
        let b = try #require(GoTime.parse("2026-11-12T00:00:00Z"))
        #expect(a.timeIntervalSince1970 == b.timeIntervalSince1970)
    }

    @Test func fractionalSeconds() throws {
        let base = try #require(GoTime.parse("2026-11-12T09:00:00+09:00"))
        let half = try #require(GoTime.parse("2026-11-12T09:00:00.5+09:00"))
        let nano = try #require(GoTime.parse("2026-11-12T09:00:00.123456789+09:00"))
        #expect(abs(half.timeIntervalSince(base) - 0.5) < 1e-6)
        #expect(abs(nano.timeIntervalSince(base) - 0.123456789) < 1e-6)
    }

    @Test func invalidIsNil() {
        #expect(GoTime.parse("2026-11-12 09:00") == nil)
    }
}
