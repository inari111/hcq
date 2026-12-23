import Testing
@testable import HcqKit

@Suite(.timeLimit(.minutes(1))) struct APIErrorTests {
    @Test func localizedDescriptionIsJapaneseWithMessage() {
        let cases: [(APIError, [String])] = [
            (.transport("サーバーに接続できない"), ["つながらない", "サーバーに接続できない"]),
            (.forbidden("bad token"), ["403", "token", "Origin", "Host", "起動し直す"]),
            (.conflict("ユーザーが閉じた依頼ではない"), ["409", "ユーザーが閉じた依頼ではない"]),
            (.unknownResult, ["結果が分からない"]),
            (.server(status: 500, message: "boom"), ["500", "boom"]),
        ]
        for (error, parts) in cases {
            let text = error.localizedDescription
            for part in parts { #expect(text.contains(part), "\(text)") }
            #expect(!text.contains("HcqKit.APIError"))
        }
    }

    // サーバーの 403 の文は、Web 版での直し方（URL から開く）か英語なので、アプリでは出さない
    @Test func forbiddenHidesServerText() {
        let text = APIError.forbidden("token が違う。hcq serve が表示した URL から開く").localizedDescription
        #expect(!text.contains("URL"))
        #expect(!APIError.forbidden("forbidden host").localizedDescription.contains("forbidden"))
    }

    // 409 は、項目が先に変わったときだけでなく、閉じていない依頼を送り直したときにも返る
    @Test func conflictDoesNotClaimSomethingChanged() {
        #expect(!APIError.conflict("ユーザーが閉じた依頼ではない").localizedDescription.contains("先に変わっていた"))
    }

    @Test func emptyMessageLeavesNoColon() {
        let all: [APIError] = [.forbidden(""), .notFound(""), .conflict(""), .badRequest(""),
                               .server(status: 502, message: ""), .transport(""), .decoding("")]
        for e in all {
            #expect(!e.localizedDescription.hasSuffix(":"), "\(e)")
            #expect(!e.localizedDescription.hasSuffix(": "), "\(e)")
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
