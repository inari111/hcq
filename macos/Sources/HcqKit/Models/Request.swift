import Foundation

public struct RequestNote: Decodable, Equatable, Sendable {
    public let at: Date
    public let text: String
}

/// 依頼に紐づけた子（Rex のタブ 1 つ）。
public struct LinkedChild: Decodable, Equatable, Sendable {
    public let name: String
    public let block: String
    public let startedAt: Date

    enum CodingKeys: String, CodingKey {
        case name, block
        case startedAt = "started_at"
    }
}

/// ユーザーが依頼を閉じたことを司令塔に知らせた結果。Item の delivery と違い、送り先 `to` がある。
public struct RequestDelivery: Decodable, Equatable, Sendable {
    public let to: String
    public let state: String
    public let error: String
    public let attempts: Int
    public let at: Date

    enum CodingKeys: String, CodingKey { case to, state, error, attempts, at }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        to = try c.decode(String.self, forKey: .to)
        state = try c.decode(String.self, forKey: .state)
        error = try c.value(.error, default: "")
        attempts = try c.decode(Int.self, forKey: .attempts)
        at = try c.decode(Date.self, forKey: .at)
    }
}

/// 依頼の記録。POST（閉じる・知らせ直す）の素の応答でもある。
public struct Request: Decodable, Equatable, Sendable {
    public let id: String
    public let org: String
    public let title: String
    public let summary: String
    public let state: String
    public let plan: String
    public let items: [String]
    public let linkedChildren: [LinkedChild]
    public let notes: [RequestNote]
    public let createdAt: Date
    public let updatedAt: Date
    public let delivery: RequestDelivery?

    enum CodingKeys: String, CodingKey {
        case id, org, title, summary, state, plan, items
        case linkedChildren = "linked_children"
        case notes
        case createdAt = "created_at"
        case updatedAt = "updated_at"
        case delivery
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        org = try c.decode(String.self, forKey: .org)
        title = try c.decode(String.self, forKey: .title)
        summary = try c.value(.summary, default: "")
        state = try c.decode(String.self, forKey: .state)
        plan = try c.value(.plan, default: "")
        items = try c.value(.items, default: [])
        linkedChildren = try c.value(.linkedChildren, default: [])
        notes = try c.value(.notes, default: [])
        createdAt = try c.decode(Date.self, forKey: .createdAt)
        updatedAt = try c.decode(Date.self, forKey: .updatedAt)
        delivery = try c.decodeIfPresent(RequestDelivery.self, forKey: .delivery)
    }
}

public struct TimelineEvent: Decodable, Equatable, Sendable {
    public let at: Date
    public let kind: String
    public let who: String
    public let text: String
    public let item: String
    public let ref: String
    public let warn: Bool

    enum CodingKeys: String, CodingKey { case at, kind, who, text, item, ref, warn }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        at = try c.decode(Date.self, forKey: .at)
        kind = try c.decode(String.self, forKey: .kind)
        who = try c.value(.who, default: "")
        text = try c.decode(String.self, forKey: .text)
        item = try c.value(.item, default: "")
        ref = try c.value(.ref, default: "")
        warn = try c.value(.warn, default: false)
    }
}

/// 画面に出す依頼 1 件。Request に、子・紐づいた項目・表示上の状態・プランの進み具合が付く。
@dynamicMemberLookup
public struct RequestView: Decodable, Equatable, Sendable {
    public let request: Request
    public let view: String
    public let viewLabel: String
    /// 進行中の children は Terminal（ボードのカード直下の children は BoardChild で別の型）。
    public let children: [Terminal]
    public let childrenFrom: String
    public let childrenError: String
    public let linkedItems: [Item]
    public let userTurn: Int
    public let timeline: [TimelineEvent]
    public let notice: String
    public let planProgress: PlanView?

    public subscript<T>(dynamicMember path: KeyPath<Request, T>) -> T { request[keyPath: path] }

    enum CodingKeys: String, CodingKey {
        case view
        case viewLabel = "view_label"
        case children
        case childrenFrom = "children_from"
        case childrenError = "children_error"
        case linkedItems = "linked_items"
        case userTurn = "user_turn"
        case timeline, notice
        case planProgress = "plan_progress"
    }

    public init(from decoder: Decoder) throws {
        request = try Request(from: decoder)
        let c = try decoder.container(keyedBy: CodingKeys.self)
        view = try c.decode(String.self, forKey: .view)
        viewLabel = try c.decode(String.self, forKey: .viewLabel)
        children = try c.value(.children, default: [])
        childrenFrom = try c.value(.childrenFrom, default: "")
        childrenError = try c.value(.childrenError, default: "")
        linkedItems = try c.value(.linkedItems, default: [])
        userTurn = try c.value(.userTurn, default: 0)
        timeline = try c.value(.timeline, default: [])
        notice = try c.value(.notice, default: "")
        planProgress = try c.decodeIfPresent(PlanView.self, forKey: .planProgress)
    }
}
