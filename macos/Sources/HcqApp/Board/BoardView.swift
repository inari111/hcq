import HcqKit
import SwiftUI

/// ボードの表示。左に進行状況の欄、その右に 4 つの列を並べ、カードを開いたときだけ、右に詳細を出す（app.js:990-999）。
struct BoardView: View {
    @Environment(AppEnvironment.self) private var env

    var body: some View {
        let board = env.app.board
        GeometryReader { geometry in
            let card = board.open ? board.selected : nil
            let detail = card == nil ? 0 : max(340, geometry.size.width * 0.36)
            // 詳細を開け閉めしても、列の側のスクロールの位置を保つ。そのため、列の側は条件の外に置く
            HStack(spacing: 0) {
                if board.loaded, board.loadError == nil, BoardNav.showsSide(width: geometry.size.width, detail: detail) {
                    BoardSideView().frame(width: BoardNav.sideWidth)
                }
                BoardColumns()
                    .frame(maxWidth: .infinity)
                if let card {
                    Divider()
                    BoardDetailView(card: card)
                        .frame(width: detail)
                }
            }
        }
    }
}

/// 4 つの列。列ごとに縦にスクロールする。まとめてスクロールすると、長い列を読むあいだに、ほかの列が見えなくなるため。
private struct BoardColumns: View {
    @Environment(AppEnvironment.self) private var env
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var frames = CardFrames()
    @State private var flights: [Flight] = []

    private static let spacing: CGFloat = 14
    private static let padding: CGFloat = 18
    private static let minColumnWidth: CGFloat = 210

    var body: some View {
        let board = env.app.board
        Group {
            if let error = board.loadError {
                message(error)
            } else if !board.loaded {
                message("読み込み中…") // app.js:1177
            } else {
                GeometryReader { geometry in
                    ScrollViewReader { proxy in
                        ScrollView(.horizontal) { columns(in: geometry.size) }
                            .scrollBounceBehavior(.basedOnSize, axes: .horizontal)
                            .onChange(of: board.selected?.column, initial: true) { _, col in
                                if let col { proxy.scrollTo(col) }
                            }
                    }
                }
                .coordinateSpace(.named(CardFrames.space))
                .overlay(alignment: .topLeading) { flightLayer }
                .clipped()
                .onChange(of: board.cards) { old, new in fly(from: old, to: new) }
            }
        }
        .background(Tint.card)
    }

    private func columns(in size: CGSize) -> some View {
        let ids = BoardColumnID.allCases
        let free = size.width - Self.padding * 2 - Self.spacing * CGFloat(ids.count - 1)
        let width = max(Self.minColumnWidth, free / CGFloat(ids.count))
        // 「N 分前」を読み直しのたびに進めるため、今の時刻をここで読んで渡す。カードの中で読むと、中身が同じカードは描き直されない
        let now = Date.now
        return HStack(alignment: .top, spacing: Self.spacing) {
            ForEach(ids, id: \.self) { col in
                BoardColumnView(column: col, now: now, frames: frames, flying: Set(flights.map(\.id)))
                    .frame(width: width)
                    .id(col.rawValue)
            }
        }
        .padding(Self.padding)
        .frame(height: size.height)
    }

    // MARK: 列を移る動き

    /// 前の場所から今の場所へ飛ぶカード。列はそれぞれ自分の範囲で切れるので、列の上に重ねて描く。
    private struct Flight: Identifiable {
        let card: BoardCard
        let from: CGRect
        let to: CGRect
        var id: String { card.key }
    }

    private var flightLayer: some View {
        ForEach(flights) { f in
            FlyingCard(card: f.card, from: f.from, to: f.to) { flights.removeAll { $0.id == f.id } }
        }
        .allowsHitTesting(false)
        .accessibilityHidden(true)
    }

    private func fly(from old: [BoardCard], to new: [BoardCard]) {
        guard !reduceMotion else { return }
        let start = BoardNav.moved(from: old, to: new).compactMap { key in frames.rects[key].map { (key, $0) } }
        guard !start.isEmpty else { return }
        // 今の場所は、並べ直したあとに決まる
        Task {
            flights = start.compactMap { key, from in
                guard let card = new.first(where: { $0.key == key }), let to = frames.rects[key], to != from else { return nil }
                return Flight(card: card, from: from, to: to)
            }
        }
    }

    private func message(_ text: String) -> some View {
        Text(verbatim: text)
            .foregroundStyle(Tint.muted)
            .padding(16)
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
    }
}

/// カードが今ある場所。スクロールのたびに変わるので、画面を描き直さないよう、監視されない入れ物に置く。
@MainActor
final class CardFrames {
    nonisolated static let space = "board"
    var rects: [String: CGRect] = [:]
}

/// 列を移るあいだだけ出す、カードの絵。
private struct FlyingCard: View {
    let card: BoardCard
    let from: CGRect
    let to: CGRect
    let finished: () -> Void
    @State private var arrived = false

    var body: some View {
        let rect = arrived ? to : from
        CardView(card: card, now: .now, selected: false, dragged: false)
            .frame(width: rect.width)
            .shadow(color: .black.opacity(0.25), radius: 12, y: 6)
            .rotationEffect(.degrees(arrived ? 0 : -2))
            .offset(x: rect.minX, y: rect.minY)
            .onAppear {
                withAnimation(.smooth(duration: 0.6)) { arrived = true } completion: { finished() }
            }
    }
}

/// ボードの右の詳細。上の欄の下に、項目・依頼・そのほかのカードの詳細を出す（app.js:1244-1254）。
private struct BoardDetailView: View {
    let card: BoardCard
    @Environment(AppEnvironment.self) private var env

    var body: some View {
        let app = env.app
        VStack(spacing: 0) {
            BoardHeadView(card: card)
            Divider()
            if app.board.shownItem != nil {
                if app.shownDetail != nil {
                    ItemDetailView()
                } else {
                    Text("読み込み中…") // app.js:1250
                        .foregroundStyle(Tint.muted)
                        .frame(maxWidth: .infinity, maxHeight: .infinity)
                }
            } else if let request = app.board.shownRequest {
                RequestDetailView(request: request, columnTag: BoardLabels.columnTag(card)) { app.board.openItem($0) }
                    .id(request.key)
            } else {
                ChildDetailView(card: card)
            }
        }
        .frame(maxHeight: .infinity, alignment: .top)
    }
}
