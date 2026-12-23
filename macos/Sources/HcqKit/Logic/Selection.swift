import Foundation

/// 回答のあとに選ぶ項目（app.js:423-428）。`order` は回答の前の並び。
/// 回答で org の順番が変わっても、直前に見えていた並びで、次、無ければ前へ進む。
/// 「…も表示」のときは、回答した項目が一覧に残るので動かさない。
/// 並びに無いとき、次も前も無いときも、選んだままにする（次の読み直しが選び直す）。
public func selectionAfterAnswer(answered: ItemKey, order: [ItemKey], showAll: Bool) -> ItemKey? {
    guard !showAll, let i = order.firstIndex(of: answered) else { return answered }
    if i + 1 < order.count { return order[i + 1] }
    if i > 0 { return order[i - 1] }
    return answered
}

/// j / k で選ぶもの（app.js:398-406、621-628）。端では止まる。選んでいるものが並びに無ければ、先頭から数える。
public func selectionAfterMove<K: Equatable>(_ selection: K?, order: [K], delta: Int) -> K? {
    guard !order.isEmpty else { return selection }
    let i = order.firstIndex { $0 == selection } ?? -1
    return order[min(order.count - 1, max(0, i + delta))]
}
