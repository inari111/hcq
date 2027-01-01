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
    /// 項目が紐づいている依頼。無ければ空。
    public let requestID: String
    public let requestTitle: String
    public let summary: String
    /// AI の返事で変わった所。
    public let update: String
    /// 画面で見分ける名前。並びの番号が要るので、BoardResponse を読むときに付ける。
    public internal(set) var key = ""

    enum CodingKeys: String, CodingKey {
        case kind, org, id, title, column, folded, reason, action
        case actionLabel = "action_label"
        case at, priority, type, dropped, waiting, children, request, summary, update
        case requestID = "request_id"
        case requestTitle = "request_title"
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
        requestID = try c.value(.requestID, default: "")
        requestTitle = try c.value(.requestTitle, default: "")
        summary = try c.value(.summary, default: "")
        update = try c.value(.update, default: "")
    }
}

/// 動いている子（internal/overview/kanban.go の CrewMember）。
public struct CrewMember: Decodable, Equatable, Sendable {
    public let org: String
    public let name: String
    public let status: String
    /// 子が自分で報告した、いましていること。無ければ空。
    public let activity: String
    public let stopReason: String
    public let requestTitle: String

    enum CodingKeys: String, CodingKey {
        case org, name, status, activity
        case stopReason = "stop_reason"
        case requestTitle = "request_title"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        org = try c.decode(String.self, forKey: .org)
        name = try c.decode(String.self, forKey: .name)
        status = try c.value(.status, default: "")
        activity = try c.value(.activity, default: "")
        stopReason = try c.value(.stopReason, default: "")
        requestTitle = try c.value(.requestTitle, default: "")
    }
}

/// 終わっていない依頼の進み具合（internal/web/board.go の boardProgress）。
public struct BoardProgress: Decodable, Equatable, Sendable {
    public let org: String
    public let id: String
    public let title: String
    public let answered: Int
    public let items: Int
    public let planDone: Int
    public let planTotal: Int
    public let planNext: String
    public var key: String { "\(org)/\(id)" }

    enum CodingKeys: String, CodingKey {
        case org, id, title, answered, items
        case planDone = "plan_done"
        case planTotal = "plan_total"
        case planNext = "plan_next"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        org = try c.decode(String.self, forKey: .org)
        id = try c.decode(String.self, forKey: .id)
        title = try c.decode(String.self, forKey: .title)
        answered = try c.value(.answered, default: 0)
        items = try c.value(.items, default: 0)
        planDone = try c.value(.planDone, default: 0)
        planTotal = try c.value(.planTotal, default: 0)
        planNext = try c.value(.planNext, default: "")
    }
}
