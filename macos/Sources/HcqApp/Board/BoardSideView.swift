import HcqKit
import SwiftUI

/// 進行状況の欄。あなた待ちと動いている子の件数、子がいましていること、依頼の進み具合。
/// カードだけでは、何が進み、何が止まっているかを、列をまたいで読み合わせないと分からないため。
struct BoardSideView: View {
    @Environment(AppEnvironment.self) private var env

    var body: some View {
        let board = env.app.board
        ScrollView {
            VStack(alignment: .leading, spacing: 12) {
                HStack(spacing: 10) {
                    tile("あなた待ち", BoardNav.yourTurnCount(board.cards))
                    tile("動いている子", board.crew.count { $0.status == "working" })
                }
                panel("エージェント") { crew(board) }
                panel("依頼の進み具合") { progress(board.progress) }
            }
            .padding(.vertical, 18)
            .padding(.leading, 18)
            .padding(.trailing, 4)
        }
        .background(Tint.card)
    }

    private func tile(_ title: String, _ count: Int) -> some View {
        VStack(alignment: .leading, spacing: 2) {
            Text(verbatim: title).font(.caption).foregroundStyle(Tint.muted)
            Text(verbatim: String(count)).font(.title.bold().monospacedDigit()).contentTransition(.numericText())
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .modifier(Panel())
        .accessibilityElement(children: .combine)
    }

    private func panel(_ title: String, @ViewBuilder content: () -> some View) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            Text(verbatim: title).font(.headline)
            content()
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .modifier(Panel())
    }

    // MARK: エージェント

    @ViewBuilder
    private func crew(_ board: BoardModel) -> some View {
        ForEach(Array(board.crew.enumerated()), id: \.offset) { _, m in crewRow(m) }
        // 読めない org があるのに「いない」と出すと、止まっている子を見落とす
        if !board.childErrors.isEmpty {
            Text(verbatim: BoardLabels.childErrorNote(board.childErrors)).font(.caption).foregroundStyle(Tint.ngText)
        } else if board.crew.isEmpty {
            Text("動いている子はいない").font(.callout).foregroundStyle(Tint.muted)
        }
    }

    private func crewRow(_ m: CrewMember) -> some View {
        let text = BoardLabels.crew(m)
        let stopped = m.status == "blocked" || m.status == "error"
        return HStack(alignment: .top, spacing: 10) {
            CrewRing(status: m.status)
            VStack(alignment: .leading, spacing: 1) {
                Text(verbatim: m.name.isEmpty ? "名前の無い子" : m.name).font(.callout.bold()).lineLimit(1).truncationMode(.middle)
                Text(verbatim: text.state).foregroundStyle(stopped ? Tint.ngText : Tint.muted)
                if !text.detail.isEmpty { Text(verbatim: text.detail).lineLimit(2) }
                if !m.requestTitle.isEmpty {
                    Text(verbatim: "依頼: \(m.requestTitle)").foregroundStyle(Tint.muted).lineLimit(1)
                }
            }
            .font(.caption)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .help([m.name, text.state, text.detail, m.requestTitle].filter { !$0.isEmpty }.joined(separator: "\n"))
        .accessibilityElement(children: .combine)
    }

    // MARK: 依頼の進み具合

    @ViewBuilder
    private func progress(_ list: [BoardProgress]) -> some View {
        if list.isEmpty { Text("進行中の依頼は無い").font(.callout).foregroundStyle(Tint.muted) }
        ForEach(list, id: \.key) { p in
            Button { Task { await env.app.openRequest(p) } } label: { progressRow(p).contentShape(Rectangle()) }
                .buttonStyle(.plain)
                .help("\(p.title)\n押すと、進行中の表示で開く")
        }
    }

    private func progressRow(_ p: BoardProgress) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(verbatim: p.title).font(.callout).lineLimit(2).multilineTextAlignment(.leading)
            ForEach(BoardLabels.progressBars(p), id: \.label) { bar in
                HStack(spacing: 8) {
                    Text(verbatim: bar.label).frame(width: 28, alignment: .leading)
                    ProgressBar(ratio: Double(min(bar.done, bar.total)) / Double(bar.total))
                    Text(verbatim: "\(bar.done)/\(bar.total)").monospacedDigit().frame(minWidth: 34, alignment: .trailing)
                }
            }
            .font(.caption)
            .foregroundStyle(Tint.muted)
            if let next = BoardLabels.nextStep(p) { Text(verbatim: next).font(.caption).lineLimit(2).multilineTextAlignment(.leading) }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .accessibilityElement(children: .combine)
    }
}

/// 欄の中の 1 つの囲み。
private struct Panel: ViewModifier {
    func body(content: Content) -> some View {
        let shape = RoundedRectangle(cornerRadius: 12)
        content
            .padding(12)
            .background(Color(nsColor: .textBackgroundColor), in: shape)
            .overlay(shape.strokeBorder(Tint.border))
    }
}

/// 進み具合の棒。標準の ProgressView は、アプリが前に無いあいだ灰色になり、どこまで進んだかが見えにくい。
private struct ProgressBar: View {
    let ratio: Double

    var body: some View {
        Capsule().fill(Tint.border)
            .overlay(alignment: .leading) {
                GeometryReader { g in Capsule().fill(Tint.accent).frame(width: g.size.width * ratio) }
            }
            .frame(height: 6)
            .animation(.smooth, value: ratio)
    }
}

/// 子の状態の輪。作業中だけ回る。色だけで見分けさせないよう、止まっているときは印を変える。
private struct CrewRing: View {
    let status: String
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        let tone = Tint.childStatus(status)
        ZStack {
            Circle().stroke(Tint.border, lineWidth: 2.5)
            switch status {
            case "working":
                // 動きを減らす設定では、1 枚だけ描いて止める
                SwiftUI.TimelineView(.animation(minimumInterval: 1 / 30, paused: reduceMotion)) { t in
                    Circle()
                        .trim(from: 0, to: 0.28)
                        .stroke(tone, style: StrokeStyle(lineWidth: 2.5, lineCap: .round))
                        .rotationEffect(.degrees(reduceMotion ? -90 : t.date.timeIntervalSinceReferenceDate.truncatingRemainder(dividingBy: 1.6) / 1.6 * 360))
                }
            case "blocked", "error":
                Circle().stroke(Tint.ngText, lineWidth: 2.5)
                Image(systemName: status == "error" ? "exclamationmark" : "questionmark").font(.caption.bold()).foregroundStyle(Tint.ngText)
            default:
                Image(systemName: "pause.fill").font(.system(size: 9)).foregroundStyle(Tint.muted)
            }
        }
        .frame(width: 26, height: 26)
        .accessibilityHidden(true)
    }
}
