import Foundation

public struct ItemKey: Hashable, Sendable {
    public let org: String
    public let id: String
    public init(org: String, id: String) { self.org = org; self.id = id }
}

public struct ItemOption: Decodable, Equatable, Sendable {
    public let key: String
    public let label: String
    public let recommended: Bool

    enum CodingKeys: String, CodingKey { case key, label, recommended }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        key = try c.decode(String.self, forKey: .key)
        label = try c.decode(String.self, forKey: .label)
        recommended = try c.value(.recommended, default: false)
    }
}

public struct BrainPrediction: Decodable, Equatable, Sendable {
    public let choice: String
    public let why: String

    enum CodingKeys: String, CodingKey { case choice, why }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        choice = try c.decode(String.self, forKey: .choice)
        why = try c.value(.why, default: "")
    }
}

public struct ItemAnswer: Decodable, Equatable, Sendable {
    public let action: String
    public let choice: String
    public let comment: String
    public let via: String
    public let at: Date

    enum CodingKeys: String, CodingKey { case action, choice, comment, via, at }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        action = try c.decode(String.self, forKey: .action)
        choice = try c.value(.choice, default: "")
        comment = try c.value(.comment, default: "")
        via = try c.value(.via, default: "")
        at = try c.decode(Date.self, forKey: .at)
    }
}

public struct ItemDelivery: Decodable, Equatable, Sendable {
    public let state: String
    public let error: String
    public let attempts: Int
    public let at: Date

    enum CodingKeys: String, CodingKey { case state, error, attempts, at }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        state = try c.decode(String.self, forKey: .state)
        error = try c.value(.error, default: "")
        attempts = try c.decode(Int.self, forKey: .attempts)
        at = try c.decode(Date.self, forKey: .at)
    }
}

public struct ThreadEntry: Decodable, Equatable, Sendable {
    public let role: String
    public let text: String
    public let via: String
    public let from: String
    public let changed: [String]
    public let at: Date

    enum CodingKeys: String, CodingKey { case role, text, via, from, changed, at }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        role = try c.decode(String.self, forKey: .role)
        text = try c.decode(String.self, forKey: .text)
        via = try c.value(.via, default: "")
        from = try c.value(.from, default: "")
        changed = try c.value(.changed, default: [])
        at = try c.decode(Date.self, forKey: .at)
    }
}

/// 一覧の項目、POST の応答の素の項目。
public struct Item: Decodable, Equatable, Sendable {
    public let id: String
    public let org: String
    public let type: String
    public let priority: String
    public let area: String
    public let from: String
    public let title: String
    public let summary: String
    public let options: [ItemOption]
    public let brainPrediction: BrainPrediction?
    public let evidence: [String]
    public let links: [String]
    public let copy: String
    public let createdAt: Date
    public let status: String
    public let answer: ItemAnswer?
    public let delivery: ItemDelivery?
    public let snoozeUntil: Date?
    public let brain: Bool
    public let thread: [ThreadEntry]
    public let turn: String
    public let notice: String

    public var key: ItemKey { ItemKey(org: org, id: id) }

    enum CodingKeys: String, CodingKey {
        case id, org, type, priority, area, from, title, summary, options
        case brainPrediction = "brain_prediction"
        case evidence, links, copy
        case createdAt = "created_at"
        case status, answer, delivery
        case snoozeUntil = "snooze_until"
        case brain, thread, turn, notice
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        org = try c.value(.org, default: "")
        type = try c.decode(String.self, forKey: .type)
        priority = try c.decode(String.self, forKey: .priority)
        area = try c.decode(String.self, forKey: .area)
        from = try c.decode(String.self, forKey: .from)
        title = try c.decode(String.self, forKey: .title)
        summary = try c.value(.summary, default: "")
        options = try c.value(.options, default: [])
        brainPrediction = try c.decodeIfPresent(BrainPrediction.self, forKey: .brainPrediction)
        evidence = try c.value(.evidence, default: [])
        links = try c.value(.links, default: [])
        copy = try c.value(.copy, default: "")
        createdAt = try c.decode(Date.self, forKey: .createdAt)
        status = try c.decode(String.self, forKey: .status)
        answer = try c.decodeIfPresent(ItemAnswer.self, forKey: .answer)
        delivery = try c.decodeIfPresent(ItemDelivery.self, forKey: .delivery)
        snoozeUntil = try c.decodeIfPresent(Date.self, forKey: .snoozeUntil)
        brain = try c.value(.brain, default: false)
        thread = try c.value(.thread, default: [])
        turn = try c.value(.turn, default: "")
        notice = try c.value(.notice, default: "")
    }
}

/// GET /api/items/{org}/{id} の応答。Item に本文と回答の種類が付く。
/// actions が null のときは、受け付ける回答が無い。
@dynamicMemberLookup
public struct ItemDetail: Decodable, Equatable, Sendable {
    public let item: Item
    public let body: String
    public let actions: [String]
    public let primaryAction: String
    public let negativeAction: String

    public var key: ItemKey { item.key }

    public subscript<T>(dynamicMember path: KeyPath<Item, T>) -> T { item[keyPath: path] }

    enum CodingKeys: String, CodingKey {
        case body, actions
        case primaryAction = "primary_action"
        case negativeAction = "negative_action"
    }

    public init(from decoder: Decoder) throws {
        item = try Item(from: decoder)
        let c = try decoder.container(keyedBy: CodingKeys.self)
        body = try c.value(.body, default: "")
        actions = try c.value(.actions, default: [])
        primaryAction = try c.value(.primaryAction, default: "")
        negativeAction = try c.value(.negativeAction, default: "")
    }
}
