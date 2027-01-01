import Foundation

public struct ItemsResponse: Decodable, Equatable, Sendable {
    public let items: [Item]
    public let orgs: [String]
    public let queueOrgs: [String]
    public let waitStopped: [String]
    public let now: Date

    enum CodingKeys: String, CodingKey {
        case items, orgs
        case queueOrgs = "queue_orgs"
        case waitStopped = "wait_stopped"
        case now
    }
}

public struct RequestsResponse: Decodable, Equatable, Sendable {
    public let requests: [RequestView]
    public let unlinked: [Terminal]
    public let hcError: String
    public let rexError: String
    public let enabled: Bool

    enum CodingKeys: String, CodingKey {
        case requests, unlinked
        case hcError = "hc_error"
        case rexError = "rex_error"
        case enabled
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requests = try c.value(.requests, default: [])
        unlinked = try c.value(.unlinked, default: [])
        hcError = try c.value(.hcError, default: "")
        rexError = try c.value(.rexError, default: "")
        enabled = try c.decode(Bool.self, forKey: .enabled)
    }
}

public struct PlansResponse: Decodable, Equatable, Sendable {
    public let plans: [PlanView]
}

public struct BoardResponse: Decodable, Equatable, Sendable {
    public let cards: [BoardCard]
    public let crew: [CrewMember]
    public let progress: [BoardProgress]
    public let hiddenDone: Int
    /// 子を読めなかった org と、その理由。
    public let childErrors: [String: String]

    enum CodingKeys: String, CodingKey {
        case cards, crew, progress
        case hiddenDone = "hidden_done"
        case childErrors = "child_errors"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        cards = BoardNav.keyed(try c.value(.cards, default: []))
        // 前の版の hcq は、この 2 つを返さない
        crew = try c.value(.crew, default: [])
        progress = try c.value(.progress, default: [])
        hiddenDone = try c.decode(Int.self, forKey: .hiddenDone)
        childErrors = try c.value(.childErrors, default: [:])
    }
}
