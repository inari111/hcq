import Foundation

/// `hcq serve --app` が標準出力に 1 行だけ出す ready の行。
public struct ReadyLine: Decodable, Equatable, Sendable {
    public let port: Int
    public let token: String
    public let queue: String

    private struct Wire: Decodable {
        let event: String
        let `protocol`: Int
        let port: Int
        let token: String
        let queue: String
    }

    public static func parse(_ line: String) -> ReadyLine? {
        guard let wire = try? JSONDecoder().decode(Wire.self, from: Data(line.utf8)),
              wire.event == "hcq.ready", wire.protocol == 1,
              (1...65535).contains(wire.port),
              isValidToken(wire.token)
        else { return nil }
        return ReadyLine(port: wire.port, token: wire.token, queue: wire.queue)
    }

    /// event が hcq.ready で protocol が 1 以外のとき、その protocol を返す。
    /// 版が合わないことを、10 秒待たずに伝えるために使う。
    public static func unsupportedProtocol(in line: String) -> Int? {
        struct Head: Decodable { let event: String; let `protocol`: Int }
        guard let head = try? JSONDecoder().decode(Head.self, from: Data(line.utf8)),
              head.event == "hcq.ready", head.protocol != 1 else { return nil }
        return head.protocol
    }

    // 正規表現の ^[0-9a-f]{32}$ と同じ。大文字や 32 桁でない token は、Go 側の形と違うので受けない
    private static func isValidToken(_ s: String) -> Bool {
        let bytes = Array(s.utf8)
        return bytes.count == 32 && bytes.allSatisfy { ($0 >= 0x30 && $0 <= 0x39) || ($0 >= 0x61 && $0 <= 0x66) }
    }
}
