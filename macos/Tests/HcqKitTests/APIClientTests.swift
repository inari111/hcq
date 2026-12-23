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
        guard case .decoding? = err else { Issue.record("decoding でない: \(String(describing: err))"); return }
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
