import Foundation

public struct PlanTodo: Decodable, Equatable, Sendable {
    public let text: String
    public let done: Bool
}

/// プラン 1 件（internal/web/progress.go の planView）。進み具合の欄が付く。
public struct PlanView: Decodable, Equatable, Sendable {
    public let org: String
    public let path: String
    public let repo: String
    public let folder: String
    public let registered: Bool
    public let missing: Bool
    public let error: String
    public let title: String
    public let state: String
    public let hasTodo: Bool
    public let todos: [PlanTodo]
    public let name: String
    public let done: Int
    public let total: Int
    public let next: String
    public let finished: Bool
    public let tooMany: Bool

    enum CodingKeys: String, CodingKey {
        case org, path, repo, folder, registered, missing, error, title, state
        case hasTodo = "has_todo"
        case todos, name, done, total, next, finished
        case tooMany = "too_many"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        org = try c.decode(String.self, forKey: .org)
        path = try c.decode(String.self, forKey: .path)
        repo = try c.value(.repo, default: "")
        folder = try c.value(.folder, default: "")
        registered = try c.value(.registered, default: false)
        missing = try c.value(.missing, default: false)
        error = try c.value(.error, default: "")
        title = try c.value(.title, default: "")
        state = try c.value(.state, default: "")
        hasTodo = try c.value(.hasTodo, default: false)
        todos = try c.value(.todos, default: [])
        name = try c.decode(String.self, forKey: .name)
        done = try c.decode(Int.self, forKey: .done)
        total = try c.decode(Int.self, forKey: .total)
        next = try c.value(.next, default: "")
        finished = try c.value(.finished, default: false)
        tooMany = try c.value(.tooMany, default: false)
    }
}
