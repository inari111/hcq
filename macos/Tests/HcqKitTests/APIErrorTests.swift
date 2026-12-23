import Testing
@testable import HcqKit

@Suite(.timeLimit(.minutes(1))) struct APIErrorTests {
    @Test func localizedDescriptionIsJapaneseWithMessage() {
        let cases: [(APIError, [String])] = [
            (.transport("サーバーに接続できない"), ["つながらない", "サーバーに接続できない"]),
            (.forbidden("bad token"), ["403", "bad token"]),
            (.unknownResult, ["結果が分からない"]),
            (.server(status: 500, message: "boom"), ["500", "boom"]),
        ]
        for (error, parts) in cases {
            let text = error.localizedDescription
            for part in parts { #expect(text.contains(part), "\(text)") }
            #expect(!text.contains("HcqKit.APIError"))
        }
    }

    @Test func healthCheckFailsOnlyWhenServerIsUnreachableOrTokenRejected() {
        let fails: [APIError] = [.forbidden("x"), .transport("x"), .unknownResult]
        let passes: [APIError] = [.badRequest("x"), .notFound("x"), .conflict("x"),
                                  .server(status: 500, message: "x"), .decoding("x")]
        for e in fails { #expect(e.failsHealthCheck, "\(e)") }
        for e in passes { #expect(!e.failsHealthCheck, "\(e)") }
    }
}
