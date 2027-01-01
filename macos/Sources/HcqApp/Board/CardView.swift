import HcqKit
import SwiftUI

/// カード 1 枚。上の行に優先度・種類・時刻、題、要約、変わった所、理由、すること、依頼の名前、動いている子、プランの進み具合（app.js の cardEl）。
/// 終わっていない依頼のカードには、マウスを乗せると出る「完了」ボタンを付ける。
struct CardView: View {
    let card: BoardCard
    let now: Date
    let selected: Bool
    let dragged: Bool
    @Environment(AppEnvironment.self) private var env
    @Environment(KeyRouter.self) private var router
    @State private var hovering = false
    @FocusState private var doneFocused: Bool

    var body: some View {
        let shape = RoundedRectangle(cornerRadius: 12)
        VStack(alignment: .leading, spacing: 6) {
            meta
            Text(verbatim: card.title)
                .fontWeight(card.column == BoardColumnID.done.rawValue ? .regular : .semibold)
                .foregroundStyle(card.column == BoardColumnID.done.rawValue ? AnyShapeStyle(Tint.muted) : AnyShapeStyle(.primary))
            if let summary = BoardNav.summary(card, in: env.app.board.cards) {
                Text(verbatim: summary).font(.callout).lineLimit(4)
            }
            if !card.update.isEmpty {
                Text(verbatim: card.update).font(.callout).foregroundStyle(Tint.accent).lineLimit(3)
            }
            // 変わった所を出すときは、返事が来たことも分かるので、理由（AI から返事が来た）を重ねない
            if !card.reason.isEmpty, card.update.isEmpty {
                Text(verbatim: card.reason)
                    .font(.callout)
                    .foregroundStyle(card.column == BoardColumnID.check.rawValue ? Tint.ngText : Tint.muted)
            }
            if let todo = BoardLabels.todo(card) {
                Text(verbatim: todo)
                    .font(.callout)
                    .padding(.horizontal, 8)
                    .padding(.vertical, 5)
                    .background(Tint.card, in: RoundedRectangle(cornerRadius: 6))
            }
            if let line = BoardLabels.requestLine(card) {
                Text(verbatim: line).font(.caption).foregroundStyle(Tint.muted).lineLimit(1).help(line)
            }
            children
            plan
        }
        .fixedSize(horizontal: false, vertical: true)
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(12)
        .background(Color(nsColor: .textBackgroundColor), in: shape)
        .overlay(shape.strokeBorder(border, lineWidth: selected ? 2 : 1))
        .overlay(alignment: .topTrailing) { doneButton }
        .contentShape(shape)
        .opacity(dragged ? 0.45 : 1)
        .onHover { hovering = $0 }
        .onTapGesture { env.app.board.openCard(card.key) }
    }

    private var border: AnyShapeStyle {
        if selected { return AnyShapeStyle(Tint.accent) }
        guard hovering, let col = BoardColumnID(rawValue: card.column) else { return AnyShapeStyle(Tint.border) }
        return AnyShapeStyle(Tint.column(col))
    }

    private var meta: some View {
        HStack(alignment: .firstTextBaseline, spacing: 6) {
            // 1 つの org に絞っているときは、どのカードも同じなので出さない
            if env.app.org == nil {
                let color = Tint.org(BoardNav.orgColorIndex(card.org))
                Text(verbatim: BoardLabels.initial(org: card.org))
                    .bold()
                    .foregroundStyle(color.text)
                    .frame(width: 22, height: 22)
                    .background(color.background, in: RoundedRectangle(cornerRadius: 6))
                    .accessibilityHidden(true)
                Text(verbatim: card.org).bold().lineLimit(1)
            }
            if card.kind == "item" {
                Text(verbatim: card.priority).bold().foregroundStyle(Tint.priority(card.priority))
                Text(verbatim: BoardLabels.typeName(card.type)).lineLimit(1)
            } else if let kind = BoardLabels.kind(card) {
                Text(verbatim: kind)
            }
            if card.dropped { Tag(text: "取り下げ") }
            newTag
            Spacer(minLength: 0)
            // 「完了」ボタンは、時刻の上に重ねて出す
            if let at = card.at { Text(verbatim: RequestLabels.since(at, now: now)).lineLimit(1).fixedSize() }
        }
        .font(.caption)
        .foregroundStyle(Tint.muted)
    }

    /// ボードを開いているあいだに来て、まだ開いていない項目の印。
    @ViewBuilder
    private var newTag: some View {
        if card.kind == "item", env.app.board.newItems.contains(ItemKey(org: card.org, id: card.id)) {
            Tag(text: "新しい", kind: .accent).fixedSize()
        }
    }

    @ViewBuilder
    private var children: some View {
        let live = BoardLabels.liveChildren(card)
        if !live.isEmpty {
            FlowLayout(spacing: 12) {
                ForEach(Array(live.enumerated()), id: \.offset) { _, k in
                    HStack(spacing: 4) {
                        Circle().fill(Tint.childStatus(k.status)).frame(width: 8, height: 8)
                        Text(verbatim: BoardLabels.child(k))
                    }
                }
            }
            .font(.caption)
            .foregroundStyle(Tint.muted)
        }
    }

    @ViewBuilder
    private var plan: some View {
        if let p = BoardLabels.plan(card) {
            HStack(spacing: 6) {
                Text(verbatim: p.text)
                ProgressView(value: Double(min(p.done, p.total)), total: Double(p.total))
                    .progressViewStyle(.linear)
                    .tint(Tint.accent)
                    .frame(width: 84)
            }
            .font(.caption)
            .foregroundStyle(Tint.muted)
        }
    }

    /// カードを押すと詳細が開くが、このボタンの押下はカードに伝わらない（app.js:1237-1240）。
    @ViewBuilder
    private var doneButton: some View {
        if BoardNav.closable(card), let request = card.request {
            Button { router.askToClose(request) } label: {
                Text("完了")
                    .font(.caption)
                    .foregroundStyle(Tint.okText)
                    .padding(.horizontal, 10)
                    .padding(.vertical, 2)
                    .background(Tint.okBackground, in: Capsule())
                    .overlay(Capsule().strokeBorder(Tint.okText))
                    .contentShape(Capsule())
            }
            .buttonStyle(.plain)
            .focused($doneFocused)
            .help("依頼を閉じて、司令塔に知らせる（x と同じ）")
            .accessibilityLabel(Text(verbatim: "依頼「\(card.title)」を完了にする"))
            .padding(10)
            // キーボードでボタンに移ったときも出す。出さないと、見えないボタンにフォーカスが残る
            .opacity(hovering || doneFocused ? 1 : 0)
        }
    }
}
