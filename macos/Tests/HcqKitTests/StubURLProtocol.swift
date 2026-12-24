import Foundation

/// テスト用に URLSession の通信を差し替える。
/// テストは並列に動くので、スタブは 127.0.0.1 のポートごとに持つ。テストごとに別のポートを使えば、互いに干渉しない。
final class StubURLProtocol: URLProtocol, @unchecked Sendable {
    enum Reply {
        case response(status: Int, body: Data, headers: [String: String] = [:])
        case redirect(to: String)
        case failure(URLError.Code)
    }

    struct Captured: Sendable {
        let request: URLRequest
        let body: Data
    }

    private static let lock = NSLock()
    nonisolated(unsafe) private static var replies: [Int: Reply] = [:]
    nonisolated(unsafe) private static var captured: [Int: [Captured]] = [:]
    nonisolated(unsafe) private static var nextPort = 20000

    /// 他のテストと重ならないポートを割り当て、返答を登録する。
    static func register(_ reply: Reply) -> Int {
        lock.lock()
        defer { lock.unlock() }
        nextPort += 1
        replies[nextPort] = reply
        return nextPort
    }

    static func requests(port: Int) -> [Captured] {
        lock.lock()
        defer { lock.unlock() }
        return captured[port] ?? []
    }

    static func session() -> URLSession {
        let c = URLSessionConfiguration.ephemeral
        c.protocolClasses = [StubURLProtocol.self]
        return URLSession(configuration: c)
    }

    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }

    override func startLoading() {
        guard let url = request.url, let port = url.port else { return }
        // URLProtocol には本文が httpBodyStream で来る
        var body = request.httpBody ?? Data()
        if let stream = request.httpBodyStream {
            stream.open()
            var buf = [UInt8](repeating: 0, count: 4096)
            while stream.hasBytesAvailable {
                let n = stream.read(&buf, maxLength: buf.count)
                if n <= 0 { break }
                body.append(buf, count: n)
            }
            stream.close()
        }
        Self.lock.lock()
        Self.captured[port, default: []].append(Captured(request: request, body: body))
        let reply = Self.replies[port]
        Self.lock.unlock()

        switch reply {
        case .response(let status, let data, let headers)?:
            let r = HTTPURLResponse(url: url, statusCode: status, httpVersion: "HTTP/1.1", headerFields: headers)!
            client?.urlProtocol(self, didReceive: r, cacheStoragePolicy: .notAllowed)
            client?.urlProtocol(self, didLoad: data)
            client?.urlProtocolDidFinishLoading(self)
        case .redirect(let to)?:
            let r = HTTPURLResponse(url: url, statusCode: 302, httpVersion: "HTTP/1.1", headerFields: ["Location": to])!
            client?.urlProtocol(self, wasRedirectedTo: URLRequest(url: URL(string: to)!), redirectResponse: r)
            // 追わないと決められたときは、302 がそのまま最終の応答になる。追う場合は、ここで止められる
            client?.urlProtocol(self, didReceive: r, cacheStoragePolicy: .notAllowed)
            client?.urlProtocolDidFinishLoading(self)
        case .failure(let code)?:
            client?.urlProtocol(self, didFailWithError: URLError(code))
        case nil:
            client?.urlProtocol(self, didFailWithError: URLError(.badServerResponse))
        }
    }

    override func stopLoading() {}
}
