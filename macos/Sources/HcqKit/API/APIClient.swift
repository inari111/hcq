import Foundation

public struct Connection: Sendable, Equatable {
    public let port: Int
    public let token: String
    public let generation: Int

    public init(port: Int, token: String, generation: Int) {
        self.port = port
        self.token = token
        self.generation = generation
    }

    public var baseURL: URL { URL(string: "http://127.0.0.1:\(port)")! }
}

public protocol HcqAPI: Sendable {
    func items(org: String?, all: Bool) async throws(APIError) -> ItemsResponse
    func item(_ key: ItemKey) async throws(APIError) -> ItemDetail
    func answer(_ key: ItemKey, action: String, choice: String?, comment: String, seen: Int) async throws(APIError) -> Item
    func reply(_ key: ItemKey, comment: String) async throws(APIError) -> Item
    func snooze(_ key: ItemKey, minutes: Int) async throws(APIError) -> Item
    func toggleBrain(_ key: ItemKey) async throws(APIError) -> Item
    func redeliverItem(_ key: ItemKey) async throws(APIError) -> Item
    func requests(org: String?, all: Bool) async throws(APIError) -> RequestsResponse
    func closeRequest(org: String, id: String) async throws(APIError) -> Request
    func redeliverRequest(org: String, id: String) async throws(APIError) -> Request
    func plans(org: String?, all: Bool) async throws(APIError) -> PlansResponse
    func board(org: String?) async throws(APIError) -> BoardResponse
    func evidenceURL(_ key: ItemKey, name: String) -> URL
}

public final class APIClient: HcqAPI {
    private let connection: Connection
    private let session: URLSession

    public init(connection: Connection, session: URLSession = .shared) {
        self.connection = connection
        self.session = session
    }

    // MARK: 項目

    public func items(org: String?, all: Bool) async throws(APIError) -> ItemsResponse {
        try await send(.get, "/api/items", query: listQuery(org: org, all: all))
    }

    public func item(_ key: ItemKey) async throws(APIError) -> ItemDetail {
        try await send(.get, itemPath(key))
    }

    public func answer(_ key: ItemKey, action: String, choice: String?, comment: String, seen: Int) async throws(APIError) -> Item {
        // seen は 0 も送る。Go 側は欄が無いことと 0 を区別するため
        try await send(.post, itemPath(key) + "/answer",
                       body: AnswerBody(action: action, choice: choice ?? "", comment: comment, seen: seen))
    }

    public func reply(_ key: ItemKey, comment: String) async throws(APIError) -> Item {
        try await send(.post, itemPath(key) + "/reply", body: ["comment": comment])
    }

    public func snooze(_ key: ItemKey, minutes: Int) async throws(APIError) -> Item {
        try await send(.post, itemPath(key) + "/snooze", body: ["minutes": minutes])
    }

    public func toggleBrain(_ key: ItemKey) async throws(APIError) -> Item {
        try await send(.post, itemPath(key) + "/brain")
    }

    public func redeliverItem(_ key: ItemKey) async throws(APIError) -> Item {
        try await send(.post, itemPath(key) + "/redeliver")
    }

    // MARK: 依頼・プラン・ボード

    public func requests(org: String?, all: Bool) async throws(APIError) -> RequestsResponse {
        try await send(.get, "/api/requests", query: listQuery(org: org, all: all))
    }

    public func closeRequest(org: String, id: String) async throws(APIError) -> Request {
        try await send(.post, requestPath(org: org, id: id) + "/close")
    }

    public func redeliverRequest(org: String, id: String) async throws(APIError) -> Request {
        try await send(.post, requestPath(org: org, id: id) + "/redeliver")
    }

    public func plans(org: String?, all: Bool) async throws(APIError) -> PlansResponse {
        try await send(.get, "/api/plans", query: listQuery(org: org, all: all))
    }

    public func board(org: String?) async throws(APIError) -> BoardResponse {
        try await send(.get, "/api/board", query: listQuery(org: org, all: false))
    }

    /// 画像と動画はヘッダーを付けにくいので、token をクエリに付ける（設計 7.1）。
    public func evidenceURL(_ key: ItemKey, name: String) -> URL {
        var c = URLComponents()
        c.scheme = "http"
        c.host = "127.0.0.1"
        c.port = connection.port
        c.percentEncodedPath = itemPath(key) + "/evidence/" + Self.escape(name)
        c.queryItems = [URLQueryItem(name: "token", value: connection.token)]
        return c.url!
    }

    // MARK: 共通の経路

    private enum Method: String { case get = "GET", post = "POST" }

    private struct AnswerBody: Encodable {
        let action: String
        let choice: String
        let comment: String
        let seen: Int
    }

    /// パスの 1 区間として使える形にする（org や id に `/` や空白が入っても区切りにならない）。
    private static func escape(_ s: String) -> String {
        s.addingPercentEncoding(withAllowedCharacters: .init(charactersIn: "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-._~")) ?? s
    }

    private func itemPath(_ key: ItemKey) -> String {
        "/api/orgs/\(Self.escape(key.org))/items/\(Self.escape(key.id))"
    }

    private func requestPath(org: String, id: String) -> String {
        "/api/orgs/\(Self.escape(org))/requests/\(Self.escape(id))"
    }

    private func listQuery(org: String?, all: Bool) -> String {
        var parts: [String] = []
        if let org, !org.isEmpty { parts.append("org=" + Self.escape(org)) }
        if all { parts.append("all=1") }
        return parts.joined(separator: "&")
    }

    /// 要求を組み立てて送り、ステータスを見て、本文を読む。どの API もここを通る。
    private func send<T: Decodable>(
        _ method: Method, _ path: String, query: String = "", body: (any Encodable)? = nil
    ) async throws(APIError) -> T {
        var c = URLComponents()
        c.scheme = "http"
        c.host = "127.0.0.1"
        c.port = connection.port
        c.percentEncodedPath = path
        if !query.isEmpty { c.percentEncodedQuery = query }
        var req = URLRequest(url: c.url!)
        req.httpMethod = method.rawValue
        req.setValue(connection.token, forHTTPHeaderField: "X-Hcq-Token")
        if method != .get {
            // URLSession は Origin を付けないが、サーバーは GET 以外で Origin を調べる
            req.setValue("http://127.0.0.1:\(connection.port)", forHTTPHeaderField: "Origin")
            req.setValue("application/json", forHTTPHeaderField: "Content-Type")
            req.httpBody = Self.encode(body)
        }

        let data: Data
        let response: URLResponse
        do {
            (data, response) = try await session.data(for: req, delegate: RefuseRedirect())
        } catch {
            // POST は応答が無くてもサーバーが処理した可能性があり、送り直すと二重になる
            if method == .post { throw .unknownResult }
            throw .transport((error as? URLError)?.localizedDescription ?? "通信に失敗した")
        }
        guard let http = response as? HTTPURLResponse else {
            if method == .post { throw .unknownResult }
            throw .transport("HTTP の応答でない")
        }
        guard (200..<300).contains(http.statusCode) else {
            throw Self.error(status: http.statusCode, data: data)
        }
        do {
            return try JSONDecoder.hcq.decode(T.self, from: data)
        } catch {
            throw .decoding(String(describing: error))
        }
    }

    /// 本文の無い POST（brain など）にも `{}` を付け、Content-Type と中身をそろえる。
    private static func encode(_ body: (any Encodable)?) -> Data {
        func enc<E: Encodable>(_ v: E) -> Data? { try? JSONEncoder().encode(v) }
        if let body, let d = enc(body) { return d }
        return Data("{}".utf8)
    }

    private static func error(status: Int, data: Data) -> APIError {
        var message = String(decoding: data, as: UTF8.self).trimmingCharacters(in: .whitespacesAndNewlines)
        if let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
           let e = obj["error"] as? String {
            message = e
        }
        switch status {
        case 400: return .badRequest(message)
        case 403: return .forbidden(message)
        case 404: return .notFound(message)
        case 409: return .conflict(message)
        default: return .server(status: status, message: message)
        }
    }
}

/// リダイレクトは追わない。token と Origin を別の場所へ持ち出さないため。
private final class RefuseRedirect: NSObject, URLSessionTaskDelegate, Sendable {
    func urlSession(
        _ session: URLSession, task: URLSessionTask,
        willPerformHTTPRedirection response: HTTPURLResponse,
        newRequest request: URLRequest
    ) async -> URLRequest? {
        nil
    }
}
