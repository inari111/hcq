import Foundation

/// Go 側が記録した API の応答（internal/web/testdata/api/）を読む。
enum Golden {
    struct Failure: Error { let message: String }

    private static var directory: URL {
        // このファイルは <repo>/macos/Tests/HcqKitTests/Golden.swift にある
        var url = URL(fileURLWithPath: #filePath)
        for _ in 0..<4 { url.deleteLastPathComponent() }
        return url.appending(path: "internal/web/testdata/api")
    }

    private static func load(_ name: String) throws -> [String: Any] {
        let data = try Data(contentsOf: directory.appending(path: "\(name).json"))
        guard let obj = try JSONSerialization.jsonObject(with: data) as? [String: Any] else {
            throw Failure(message: "\(name).json がオブジェクトでない")
        }
        return obj
    }

    /// サーバーが返した生の本文。text/plain は golden に JSON の文字列で入っているので、その文字列を返す。
    static func body(_ name: String) throws -> Data {
        let obj = try load(name)
        let body = obj["body"] as Any
        if let s = body as? String { return Data(s.utf8) }
        return try JSONSerialization.data(withJSONObject: body, options: [.fragmentsAllowed])
    }

    static func status(_ name: String) throws -> Int {
        guard let s = try load(name)["status"] as? Int else {
            throw Failure(message: "\(name).json に status が無い")
        }
        return s
    }
}
