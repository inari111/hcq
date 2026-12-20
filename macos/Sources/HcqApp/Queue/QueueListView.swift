import HcqKit
import SwiftUI

/// キューの一覧。暗いサイドバーに、org 別か優先度順で並べる（app.js:201-236、設計 8.1）。
struct QueueListView: View {
    @Environment(AppEnvironment.self) private var env
    @Environment(KeyRouter.self) private var router
    /// 最後に選んだ行を見えるところまで動かしたときの条件。読み直しだけでは動かさないため（app.js:240-250）
    @State private var revealed: RevealKey?

    /// これが変わったときだけ、選んだ行が見えるように動かす（設計 8.7）
    private struct RevealKey: Equatable {
        let view: AppView
        let org: String?
        let grouped: Bool
        let selection: ItemKey?
        let showAll: Bool
    }

    var body: some View {
        let app = env.app
        let queue = app.queue
        VStack(alignment: .leading, spacing: 0) {
            HStack {
                Text("確認事項").bold() // app.js:207
                Spacer()
                Picker("並べ方", selection: Binding(get: { queue.grouped }, set: { app.setGrouped($0) })) {
                    Text("org 別").tag(true) // app.js:208
                    Text("優先度順").tag(false)
                }
                .pickerStyle(.segmented)
                .labelsHidden()
                .fixedSize()
            }
            .padding(.horizontal, 12)
            .padding(.vertical, 8)
            Divider()
            ScrollViewReader { proxy in
                ScrollView {
                    if queue.items.isEmpty {
                        Text(verbatim: emptyText(app))
                            .foregroundStyle(Tint.muted)
                            .padding(16)
                            .frame(maxWidth: .infinity, alignment: .leading)
                    } else {
                        VStack(alignment: .leading, spacing: 0) {
                            if queue.grouped {
                                ForEach(queue.groups, id: \.org) { group in
                                    groupHeader(group)
                                    ForEach(group.items, id: \.key) { row($0) }
                                }
                            } else {
                                ForEach(queue.items, id: \.key) { row($0) }
                            }
                        }
                    }
                }
                .onChange(of: revealKey, initial: true) { reveal(proxy) }
                .onChange(of: queue.items.map(\.key)) { reveal(proxy) }
            }
        }
        .background(Color.sidebar)
        // 地が暗いので、外観にかかわらず暗い側の色で描く
        .environment(\.colorScheme, .dark)
    }

    private var revealKey: RevealKey {
        let app = env.app
        return RevealKey(view: app.view, org: app.org, grouped: app.queue.grouped,
                         selection: app.queue.selection, showAll: app.queue.showAll)
    }

    /// 選んだ行がまだ一覧に無ければ、動かさずに次の機会を待つ（app.js:247）。
    private func reveal(_ proxy: ScrollViewProxy) {
        let key = revealKey
        let queue = env.app.queue
        guard key != revealed, let sel = key.selection, queue.items.contains(where: { $0.key == sel }) else { return }
        revealed = key
        proxy.scrollTo(sel)
    }

    /// 選んだ org がキューを使っていないときと、空のときで分ける（app.js:212-215、設計 7.2）。
    private func emptyText(_ app: AppModel) -> String {
        if let org = app.org, app.queue.listLoaded, !app.queue.queueOrgs.contains(org) {
            return "\(org) はキューを使っていない"
        }
        return "キューは空です"
    }

    private func groupHeader(_ group: OrgGroup) -> some View {
        HStack(spacing: 6) {
            Text(verbatim: group.org).font(.subheadline.bold())
            Text(verbatim: String(group.items.count)).font(.caption).foregroundStyle(Tint.muted)
        }
        .padding(.horizontal, 12)
        .padding(.top, 10)
        .padding(.bottom, 4)
    }

    private func row(_ it: Item) -> some View {
        let app = env.app
        let selected = it.key == app.queue.selection
        // 終わった項目と AI の番の項目は、題を薄くする（app.css:58、90）
        let faded = it.status != "open" || it.turn == "agent"
        return HStack(alignment: .top, spacing: 8) {
            Image(systemName: Self.icon(it.type))
                .foregroundStyle(Tint.muted)
                .frame(width: 18)
            VStack(alignment: .leading, spacing: 2) {
                FlowLayout(spacing: 6) {
                    Text(verbatim: it.priority).bold().foregroundStyle(Tint.priority(it.priority))
                    // org 別で並べているか、org を選んでいるときは、org は見出しで分かる（app.js:225）
                    if !app.queue.grouped, app.org == nil { Text(verbatim: it.org).bold() }
                    Text(verbatim: it.type).foregroundStyle(Tint.muted)
                    Text(verbatim: it.area).foregroundStyle(Tint.muted)
                    if it.status != "open" { Tag(text: it.status) }
                    if it.turn == "agent" { Tag(text: "AI 対応中") }
                    if it.turn == "user", !it.thread.isEmpty { Tag(text: "AI から返事", kind: .reply) }
                    if let tag = ItemLabels.deliveryTag(it) { Tag(text: tag, kind: Self.deliveryKind(it)) }
                    if it.brain { Tag(text: "brain") }
                }
                .font(.caption)
                Text(verbatim: it.title)
                    .foregroundStyle(faded ? AnyShapeStyle(Tint.muted) : AnyShapeStyle(.primary))
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
        }
        .padding(.horizontal, 12)
        .padding(.vertical, 7)
        .background(selected ? AnyShapeStyle(Tint.selection) : AnyShapeStyle(.clear))
        .overlay(alignment: .bottom) { Rectangle().fill(Tint.border).frame(height: 1) }
        .contentShape(Rectangle())
        .onTapGesture {
            // 行のクリックでコメント欄を出る。残ると、続けて押した j などが前の項目の欄に入る
            router.leaveComment()
            // 選び直しは QueueModel を通す。詳細の読み込みと、操作の対象の確かめが付いてくる（設計 8.4）
            app.queue.select(it.key)
        }
        .id(it.key)
    }

    /// 届けの印の色（app.js:155-170）。未配達と未読は赤、配達済みは緑、知らせる前は薄い字。
    private static func deliveryKind(_ it: Item) -> Tag.Kind {
        switch it.delivery?.state {
        case "undelivered": .warn
        case "delivered": .ok
        default: it.notice == "unread" ? .warn : .queued
        }
    }

    /// 種類の印（app.js:570-579 の絵に近い SF Symbols）。
    private static func icon(_ type: String) -> String {
        switch type {
        case "decision": "arrow.triangle.branch"
        case "review": "checkmark.circle"
        case "fyi": "info.circle"
        default: "terminal"
        }
    }
}
