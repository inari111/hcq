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
        // サーバーの文は出さない。英語か、Web 版での直し方（URL から開く）なので、アプリでは役に立たない
        case .forbidden: "token か Origin か Host が合わない（403）。hcq serve を起動し直す"
        case .notFound(let m): Self.join("見つからない（404）", m)
        // 項目が先に変わったときも、閉じていない依頼を送り直したときも、409 が返る
        case .conflict(let m): Self.join("今の状態ではできない（409）", m)
        case .badRequest(let m): Self.join("受け付けられなかった（400）", m)
        case .server(let status, let m): Self.join("サーバーのエラー（\(status)）", m)
        case .unknownResult: "応答が来なかったので、結果が分からない"
        case .transport(let m): Self.join("つながらない", m)
        // 「読み込めない: 」などの後ろに続けて出すので、「読めない」を重ねない
        case .decoding(let m): Self.join("応答の形が違う", m)
        }
    }

    private static func join(_ head: String, _ message: String) -> String {
        message.isEmpty ? head : "\(head): \(message)"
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

extension APIError {
    /// 応答が来なかった理由。URLError の文は、アプリの言語の設定によって英語になるので、日本語の文に置き換える。
    static func transport(from error: any Error) -> APIError {
        guard let code = (error as? URLError)?.code else { return .transport("通信に失敗した") }
        switch code {
        case .cannotConnectToHost: return .transport("hcq serve に接続できない")
        case .timedOut: return .transport("応答が時間内に来なかった")
        case .networkConnectionLost: return .transport("通信が途中で切れた")
        case .cancelled: return .transport("読み込みを取り消した")
        default: return .transport("通信に失敗した（URLError \(code.rawValue)）")
        }
    }

    /// 応答のどの欄を読めなかったか。DecodingError の文は英語のデバッグ用なので、欄の名前だけを使う。
    static func decoding(from error: any Error) -> APIError {
        func name(_ path: [any CodingKey]) -> String {
            path.isEmpty ? "応答" : path.map { $0.intValue.map(String.init) ?? $0.stringValue }.joined(separator: ".")
        }
        switch error as? DecodingError {
        case .keyNotFound(let key, let c)?: return .decoding("\(name(c.codingPath + [key])) が無い")
        case .valueNotFound(_, let c)?: return .decoding("\(name(c.codingPath)) が null")
        case .typeMismatch(_, let c)?: return .decoding("\(name(c.codingPath)) の型が違う")
        case .dataCorrupted(let c)? where c.codingPath.isEmpty: return .decoding("JSON として読めない")
        case .dataCorrupted(let c)?: return .decoding("\(name(c.codingPath)) の値を読めない")
        default: return .decoding("")
        }
    }
}
