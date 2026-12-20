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
