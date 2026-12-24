import Foundation
import Testing
@testable import HcqKit

@Suite(.timeLimit(.minutes(1))) struct APIClientTests {
    private let key = ItemKey(org: "acme", id: "01ABC")

    private func client(_ reply: StubURLProtocol.Reply) -> (APIClient, Int) {
        let port = StubURLProtocol.register(reply)
        let c = APIClient(connection: Connection(port: port, token: "secret-token", generation: 1),
                          session: StubURLProtocol.session())
        return (c, port)
    }

    private func golden(_ name: String, status: Int = 200) throws -> StubURLProtocol.Reply {
        .response(status: status, body: try Golden.body(name))
    }

    @Test func getSendsTokenNoOrigin() async throws {
        let (c, port) = client(try golden("items"))
        _ = try await c.items(org: nil, all: false)
        let req = try #require(StubURLProtocol.requests(port: port).first).request
        #expect(req.httpMethod == "GET")
        #expect(req.value(forHTTPHeaderField: "X-Hcq-Token") == "secret-token")
        #expect(req.value(forHTTPHeaderField: "Origin") == nil)
        #expect(req.url?.query == nil)
    }

    @Test func postSendsOrigin() async throws {
        let (c, port) = client(try golden("brain"))
        _ = try await c.toggleBrain(key)
        let req = try #require(StubURLProtocol.requests(port: port).first).request
        #expect(req.httpMethod == "POST")
        #expect(req.url?.path == "/api/orgs/acme/items/01ABC/brain")
        #expect(req.value(forHTTPHeaderField: "Origin") == "http://127.0.0.1:\(port)")
        #expect(req.value(forHTTPHeaderField: "Content-Type") == "application/json")
        #expect(req.value(forHTTPHeaderField: "X-Hcq-Token") == "secret-token")
    }

    @Test func answerBodyHasSeenZero() async throws {
        let (c, port) = client(try golden("answer"))
        _ = try await c.answer(key, action: "approve", choice: nil, comment: "ok", seen: 0)
        let body = try #require(StubURLProtocol.requests(port: port).first).body
        let obj = try #require(try JSONSerialization.jsonObject(with: body) as? [String: Any])
        #expect(obj["seen"] as? Int == 0)
        #expect(obj["action"] as? String == "approve")
        #expect(obj["comment"] as? String == "ok")
        #expect(String(decoding: body, as: UTF8.self).contains("\"seen\":0"))
    }

    @Test func orgQueryIsEscaped() async throws {
        let (c, port) = client(try golden("items_all"))
        _ = try await c.items(org: "a b", all: true)
        let req = try #require(StubURLProtocol.requests(port: port).first).request
        #expect(req.url?.absoluteString == "http://127.0.0.1:\(port)/api/items?org=a%20b&all=1")
    }

    @Test func pathSegmentsAreEscaped() async throws {
        let (c, port) = client(try golden("reply"))
        _ = try await c.reply(ItemKey(org: "a b", id: "x/y"), comment: "hi")
        let req = try #require(StubURLProtocol.requests(port: port).first).request
        #expect(req.url?.absoluteString == "http://127.0.0.1:\(port)/api/orgs/a%20b/items/x%2Fy/reply")
    }

    @Test func evidenceURLCarriesToken() {
        let (c, port) = client(.failure(.cannotConnectToHost))
        let url = c.evidenceURL(key, name: "shot 1.png")
        #expect(url.absoluteString == "http://127.0.0.1:\(port)/api/orgs/acme/items/01ABC/evidence/shot%201.png?token=secret-token")
    }

    @Test(arguments: [
        ("error_403_token", APIError.forbidden("")),
        ("error_404_queue", APIError.notFound("")),
        ("error_409_answered", APIError.conflict("")),
    ])
    func mapsGoldenStatuses(name: String, kind: APIError) async throws {
        let status = try Golden.status(name)
        let body = try Golden.body(name)
        let (c, _) = client(.response(status: status, body: body))
        let err = await #expect(throws: APIError.self) { _ = try await c.item(key) }
        let message = Self.message(of: try #require(err))
        #expect(!message.isEmpty)
        switch (err, kind) {
        case (.forbidden?, .forbidden), (.notFound?, .notFound), (.conflict?, .conflict): break
        default: Issue.record("想定外の写像: \(String(describing: err))")
        }
        // 本文が JSON なら error の中身だけを message にする
        #expect(!message.hasPrefix("{"))
    }

    @Test func mapsStatuses() async throws {
        let (c, _) = client(.response(status: 500, body: Data("boom\n".utf8)))
        let err = await #expect(throws: APIError.self) { _ = try await c.board(org: nil) }
        #expect(err == .server(status: 500, message: "boom"))

        let (c2, _) = client(.response(status: 400, body: Data(#"{"error":"bad"}"#.utf8)))
        let err2 = await #expect(throws: APIError.self) { _ = try await c2.plans(org: nil, all: false) }
        #expect(err2 == .badRequest("bad"))
    }

    @Test func undecodableBodyIsDecodingError() async throws {
        let (c, _) = client(.response(status: 200, body: Data("not json".utf8)))
        let err = await #expect(throws: APIError.self) { _ = try await c.requests(org: nil, all: false) }
        #expect(err == .decoding("JSON として読めない"))
    }

    // 読めなかった欄を、日本語の文と欄の名前で示す。Swift の英語のデバッグ文を画面に出さない
    @Test(arguments: [
        (#"{"plans":[{"org":"acme"}]}"#, "plans.0.path が無い"),
        (#"{"plans":"x"}"#, "plans の型が違う"),
        (#"{"plans":[null]}"#, "plans.0 が null"),
    ])
    func decodingErrorNamesFieldInJapanese(body: String, message: String) async throws {
        let (c, _) = client(.response(status: 200, body: Data(body.utf8)))
        let err = await #expect(throws: APIError.self) { _ = try await c.plans(org: nil, all: false) }
        #expect(err == .decoding(message))
    }

    @Test(arguments: [
        (URLError.Code.cannotConnectToHost, "hcq serve に接続できない"),
        (.timedOut, "応答が時間内に来なかった"),
        (.networkConnectionLost, "通信が途中で切れた"),
        (.cancelled, "読み込みを取り消した"),
        (.badURL, "通信に失敗した（URLError -1000）"),
    ])
    func transportErrorIsJapanese(code: URLError.Code, message: String) async throws {
        let (c, _) = client(.failure(code))
        let err = await #expect(throws: APIError.self) { _ = try await c.items(org: nil, all: false) }
        #expect(err == .transport(message))
    }

    /// 経路・メソッド・本文の表。close と redeliver を取り違えても、応答の型は同じなので、型では分からない
    @Test(arguments: [
        ("snooze", "POST", "/api/orgs/acme/items/01ABC/snooze", #"{"minutes":60}"#),
        ("brain", "POST", "/api/orgs/acme/items/01ABC/brain", "{}"),
        ("redeliver_item", "POST", "/api/orgs/acme/items/01ABC/redeliver", "{}"),
        ("request_close", "POST", "/api/orgs/a%20b/requests/r%2F1/close", "{}"),
        ("request_redeliver", "POST", "/api/orgs/a%20b/requests/r%2F1/redeliver", "{}"),
        ("item_detail", "GET", "/api/orgs/acme/items/01ABC", ""),
        ("requests", "GET", "/api/requests?org=a%20b&all=1", ""),
        ("plans", "GET", "/api/plans?org=a%20b&all=1", ""),
        ("board", "GET", "/api/board?org=a%20b", ""),
    ])
    func routes(name: String, method: String, path: String, body: String) async throws {
        let (c, port) = client(try golden(name))
        switch name {
        case "snooze": _ = try await c.snooze(key, minutes: 60)
        case "brain": _ = try await c.toggleBrain(key)
        case "redeliver_item": _ = try await c.redeliverItem(key)
        case "request_close": _ = try await c.closeRequest(org: "a b", id: "r/1")
        case "request_redeliver": _ = try await c.redeliverRequest(org: "a b", id: "r/1")
        case "item_detail": _ = try await c.item(key)
        case "requests": _ = try await c.requests(org: "a b", all: true)
        case "plans": _ = try await c.plans(org: "a b", all: true)
        case "board": _ = try await c.board(org: "a b")
        default: Issue.record("表に無い: \(name)")
        }
        let sent = StubURLProtocol.requests(port: port)
        #expect(sent.count == 1)
        let one = try #require(sent.first)
        #expect(one.request.httpMethod == method)
        #expect(one.request.url?.absoluteString == "http://127.0.0.1:\(port)\(path)")
        #expect(String(decoding: one.body, as: UTF8.self) == body)
    }

    @Test func noResponseIsUnknownResult() async throws {
        let (post, _) = client(.failure(.networkConnectionLost))
        let e1 = await #expect(throws: APIError.self) { _ = try await post.reply(key, comment: "x") }
        #expect(e1 == .unknownResult)

        let (get, _) = client(.failure(.networkConnectionLost))
        let e2 = await #expect(throws: APIError.self) { _ = try await get.items(org: nil, all: false) }
        guard case .transport? = e2 else { Issue.record("transport でない: \(String(describing: e2))"); return }
    }

    @Test func refusesRedirect() async throws {
        let (c, port) = client(.redirect(to: "http://127.0.0.1:1/elsewhere"))
        let err = await #expect(throws: APIError.self) { _ = try await c.items(org: nil, all: false) }
        guard case .server(let status, _)? = err else { Issue.record("server でない: \(String(describing: err))"); return }
        #expect(status == 302)
        // 追っていれば、移り先への要求が捕まる
        #expect(StubURLProtocol.requests(port: port).count == 1)
    }

    @Test func errorsNeverContainToken() async throws {
        let (c, _) = client(.failure(.cannotConnectToHost))
        let err = await #expect(throws: APIError.self) { _ = try await c.items(org: nil, all: false) }
        #expect(!String(describing: err).contains("secret-token"))
    }

    private static func message(of e: APIError) -> String {
        switch e {
        case .forbidden(let m), .notFound(let m), .conflict(let m), .badRequest(let m): m
        case .server(_, let m), .transport(let m), .decoding(let m): m
        case .unknownResult: ""
        }
    }
}
