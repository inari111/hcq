import Foundation

public struct OrgGroup: Equatable, Sendable {
    public let org: String
    public let items: [Item]
    public init(org: String, items: [Item]) { self.org = org; self.items = items }
}

/// サーバーの並びのまま、org が初めて出た順にまとめる（app.js:180-189）。
/// 先頭の項目の優先度が高い org から並ぶので、サーバーの並びを変えない。
public func groupByOrg(_ items: [Item]) -> [OrgGroup] {
    var order: [String] = []
    var byOrg: [String: [Item]] = [:]
    for it in items {
        if byOrg[it.org] == nil { order.append(it.org) }
        byOrg[it.org, default: []].append(it)
    }
    return order.map { OrgGroup(org: $0, items: byOrg[$0] ?? []) }
}
