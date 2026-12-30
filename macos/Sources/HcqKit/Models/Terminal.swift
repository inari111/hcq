import Foundation

/// Rex で動く org のタブのいる場所（internal/rex/rex.go の Place）。
public struct RexRef: Decodable, Equatable, Sendable {
    public let session: String
    public let tab: String
    public let block: String
    public let startedAt: Date?
    public let capture: String

    enum CodingKeys: String, CodingKey {
        case session, tab, block
        case startedAt = "started_at"
        case capture
    }
}

/// hc の terminal（internal/hc/hc.go）。進行中の依頼の子と、紐づかない子に使う。
public struct Terminal: Decodable, Equatable, Sendable {
    public let address: String
    public let agent: String
    public let cwd: String
    public let name: String
    public let parent: String
    public let state: String
    public let status: String
    public let template: String
    public let turn: Int
    public let `where`: String
    public let labels: [String: String]
    public let title: String
    /// status が変わった時刻（Unix ミリ秒）。hc get で読んでいなければ無い。
    public let statusMS: Int64?
    public let rex: RexRef?

    enum CodingKeys: String, CodingKey {
        case address, agent, cwd, name, parent, state, status, template, turn
        case `where`, labels, title
        case statusMS = "status_ms"
        case rex
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        address = try c.decode(String.self, forKey: .address)
        agent = try c.value(.agent, default: "")
        cwd = try c.value(.cwd, default: "")
        name = try c.value(.name, default: "")
        parent = try c.value(.parent, default: "")
        state = try c.value(.state, default: "")
        status = try c.value(.status, default: "")
        template = try c.value(.template, default: "")
        turn = try c.value(.turn, default: 0)
        `where` = try c.value(.where, default: "")
        labels = try c.value(.labels, default: [:])
        title = try c.value(.title, default: "")
        statusMS = try c.decodeIfPresent(Int64.self, forKey: .statusMS)
        rex = try c.decodeIfPresent(RexRef.self, forKey: .rex)
    }
}
