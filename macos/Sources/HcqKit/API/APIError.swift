import Foundation

/// API の呼び出しで起こりうる失敗。message は JSON の `error` か、text/plain の本文。
/// token は、どの message にも入れない。
public enum APIError: Error, Equatable, Sendable {
    case forbidden(String)
    case notFound(String)
    case conflict(String)
    case badRequest(String)
    case server(status: Int, message: String)
    /// POST の応答が来なかった。サーバーが処理したか分からないので、自動では送り直さない。
    case unknownResult
    /// GET の応答が来なかった。
    case transport(String)
    case decoding(String)
}

// localizedDescription が空の英文にならないよう、画面に出す日本語の文を持たせる
extension APIError: LocalizedError {
    public var errorDescription: String? {
        switch self {
        case .forbidden(let m): "token か Origin が合わない（403）: \(m)"
        case .notFound(let m): "見つからない（404）: \(m)"
        case .conflict(let m): "先に変わっていた（409）: \(m)"
        case .badRequest(let m): "受け付けられなかった（400）: \(m)"
        case .server(let status, let m): "サーバーのエラー（\(status)）: \(m)"
        case .unknownResult: "応答が来なかったので、結果が分からない"
        case .transport(let m): "つながらない: \(m)"
        case .decoding(let m): "応答を読めなかった: \(m)"
        }
    }
}

extension APIError {
    /// `hcq serve` の起動の確かめで、起動の失敗に数えるか。
    /// 届かない・時間切れ・403（token が合わない）だけ数える。ほかの応答は、サーバーに届いていて token も通っているので、
    /// つながった扱いにする（1 つの org の項目が壊れて 400 になっても、ほかの画面は使えるため）。
    public var failsHealthCheck: Bool {
        switch self {
        case .forbidden, .transport, .unknownResult: true
        case .notFound, .conflict, .badRequest, .server, .decoding: false
        }
    }
}
