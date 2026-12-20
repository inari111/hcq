import Foundation

// token を、ログ・エラー表示・テストの失敗出力に出さないため、表示から外す
extension Connection: CustomStringConvertible, CustomDebugStringConvertible {
    public var description: String { "Connection(port: \(port), generation: \(generation))" }
    public var debugDescription: String { description }
}
