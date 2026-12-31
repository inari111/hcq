import Foundation

/// ボードのカード直下の子（internal/overview/kanban.go の Child）。Terminal とは別の型。
public struct BoardChild: Decodable, Equatable, Sendable {
    public let name: String
    public let live: Bool
    public let status: String
    /// 無いときは「まだ報告が無い」。
    public let statusAt: Date?

    enum CodingKeys: String, CodingKey {
        case name, live, status
        case statusAt = "status_at"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        name = try c.decode(String.self, forKey: .name)
        live = try c.value(.live, default: false)
        status = try c.value(.status, default: "")
        statusAt = try c.decodeIfPresent(Date.self, forKey: .statusAt)
    }
}

public struct WaitingItem: Decodable, Equatable, Sendable {
    public let id: String
    public let priority: String
    public let type: String
    public let title: String
    public let snoozed: Bool

    enum CodingKeys: String, CodingKey { case id, priority, type, title, snoozed }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        priority = try c.decode(String.self, forKey: .priority)
        type = try c.decode(String.self, forKey: .type)
        title = try c.decode(String.self, forKey: .title)
        snoozed = try c.value(.snoozed, default: false)
    }
}

public struct BoardCard: Decodable, Equatable, Sendable {
    public let kind: String
    public let org: String
    public let id: String
    public let title: String
    /// 列の名前のまま持つ。知らない列が 1 つ来ただけで、ボードの全部を読めなくしないため。
    public let column: String
    public let folded: Bool
    public let reason: String
    public let action: String
    public let actionLabel: String
    public let at: Date?
    public let priority: String
    public let type: String
    public let dropped: Bool
    public let waiting: [WaitingItem]
    public let children: [BoardChild]
    public let request: RequestView?
    /// 画面で見分ける名前。並びの番号が要るので、BoardResponse を読むときに付ける。
    public internal(set) var key = ""

    enum CodingKeys: String, CodingKey {
        case kind, org, id, title, column, folded, reason, action
        case actionLabel = "action_label"
        case at, priority, type, dropped, waiting, children, request
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        kind = try c.decode(String.self, forKey: .kind)
        org = try c.decode(String.self, forKey: .org)
        id = try c.decode(String.self, forKey: .id)
        title = try c.decode(String.self, forKey: .title)
        column = try c.decode(String.self, forKey: .column)
        folded = try c.value(.folded, default: false)
        reason = try c.value(.reason, default: "")
        action = try c.value(.action, default: "")
        actionLabel = try c.value(.actionLabel, default: "")
        at = try c.decodeIfPresent(Date.self, forKey: .at)
        priority = try c.value(.priority, default: "")
        type = try c.value(.type, default: "")
        dropped = try c.value(.dropped, default: false)
        waiting = try c.value(.waiting, default: [])
        children = try c.value(.children, default: [])
        request = try c.decodeIfPresent(RequestView.self, forKey: .request)
    }
}
