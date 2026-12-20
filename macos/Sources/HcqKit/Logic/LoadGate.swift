import Foundation

public enum AppView: String, CaseIterable, Sendable { case queue, requests, plans, board }

/// 読み直しの結果を使ってよいかを決める（設計 8.4 節）。
/// 古い結果を使うと、別の org や別の項目の中身が画面に出て、1〜9 が見ていない選択肢を送る。
public struct LoadGate: Sendable {
    public enum Resource: Hashable, Sendable { case items, detail(ItemKey), requests, plans, board }
    public enum ResourceKind: Hashable, Sendable { case items, requests, plans, board }

    public struct Scope: Equatable, Sendable {
        public var generation: Int
        public var org: String?
        public var view: AppView
        public var showAll: Bool
        public init(generation: Int, org: String?, view: AppView, showAll: Bool) {
            self.generation = generation; self.org = org; self.view = view; self.showAll = showAll
        }
    }

    public struct Ticket: Equatable, Sendable {
        let resource: Resource
        let serial: Int
        let scope: Scope
    }

    /// 詳細はどの項目でも 1 つの経路。選び直したら、前の項目の結果は捨てる。
    private enum Route: Hashable { case items, detail, requests, plans, board }

    private var nextSerial = 0
    private var inFlight: [Route: (resource: Resource, serial: Int)] = [:]

    public init() {}

    private static func route(_ r: Resource) -> Route {
        switch r {
        case .items: .items
        case .detail: .detail
        case .requests: .requests
        case .plans: .plans
        case .board: .board
        }
    }

    /// 同じ `r` が送り中なら nil（重ねない）。別の項目の詳細が送り中なら、そちらの結果を捨てる番号にする。
    public mutating func begin(_ r: Resource, scope: Scope) -> Ticket? {
        let route = Self.route(r)
        if let cur = inFlight[route], cur.resource == r { return nil }
        nextSerial += 1
        inFlight[route] = (r, nextSerial)
        return Ticket(resource: r, serial: nextSerial, scope: scope)
    }

    /// 結果を使ってよいか。使えない結果でも、新しい要求に取って代わられていなければ、送り中の印は外す。
    public mutating func finish(_ t: Ticket, current: Scope) -> Bool {
        let route = Self.route(t.resource)
        guard let cur = inFlight[route], cur.serial == t.serial else { return false }
        inFlight[route] = nil
        return t.scope == current
    }

    /// POST の前に呼ぶ。送り中のその資源の GET の結果は、POST の前の中身なので捨てる。
    public mutating func invalidate(_ r: Resource) {
        let route = Self.route(r)
        if let cur = inFlight[route], cur.resource == r { inFlight[route] = nil }
    }
}
