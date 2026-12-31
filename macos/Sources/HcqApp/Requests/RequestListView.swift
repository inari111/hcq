import HcqKit
import SwiftUI

/// 進行中の一覧。依頼の行と、その下の「依頼に紐づかない子」（app.js:684-721）。
struct RequestListView: View {
    @Environment(AppEnvironment.self) private var env

    var body: some View {
        let app = env.app
        let requests = app.requests
        SidebarList(revealKey: .init(view: .requests, org: app.org, selection: requests.selection, showAll: requests.showAll),
                    ids: requests.list.map(\.key)) {
            if let text = emptyText(app) {
                Text(verbatim: text).foregroundStyle(Tint.muted).padding(16)
            }
            ForEach(requests.list, id: \.key) { row($0) }
            if !requests.unlinked.isEmpty {
                Text("依頼に紐づかない子（hc の子は hcq.req のラベルが無いか当たる依頼が無い。Rex の子は hcq req child で紐づけていない）") // app.js:709
                    .font(.caption)
                    .foregroundStyle(Tint.muted)
                    .padding(.horizontal, 12)
                    .padding(.top, 10)
                    .padding(.bottom, 4)
                ForEach(Array(requests.unlinked.enumerated()), id: \.offset) { _, c in unlinked(c) }
            }
        }
    }

    private func emptyText(_ app: AppModel) -> String? {
        let requests = app.requests
        if let error = requests.loadError { return error }
        if !requests.loaded { return "読み込み中…" } // app.js:688
        return RequestLabels.emptyText(enabled: requests.enabled, isEmpty: requests.list.isEmpty, org: app.org)
    }

    private func row(_ r: RequestView) -> some View {
        let requests = env.app.requests
        return SidebarRow(title: r.title, sub: RequestLabels.childSummary(r), faded: r.isClosed, selected: r.key == requests.selection) {
            if env.app.org == nil { Text(verbatim: r.org).bold() }
            Tag(RequestLabels.viewTag(r))
            if r.userTurn > 0 { Text(verbatim: "判断待ち \(r.userTurn)").foregroundStyle(Tint.muted) }
            if let tag = RequestLabels.noticeTag(r) { Tag(tag) }
            Text(verbatim: "\(RequestLabels.since(r.updatedAt, now: .now))に更新").foregroundStyle(Tint.muted)
        }
        .onTapGesture { requests.select(r.key) }
        .id(r.key)
    }

    /// 紐づかない子の行。選べない（app.js:710-718）。
    private func unlinked(_ c: Terminal) -> some View {
        SidebarRow(title: RequestLabels.childName(c), sub: c.title, faded: false, selected: false) {
            if env.app.org == nil { Text(verbatim: c.rex?.session ?? c.labels["org"] ?? "").bold() }
            Text(verbatim: RequestLabels.childState(c)).foregroundStyle(Tint.muted)
            if let req = c.labels["hcq.req"], !req.isEmpty { Tag(text: "hcq.req=\(req) の依頼が無い", kind: .warn) }
            if c.rex != nil { Tag(text: "hcq req child <依頼 id> --name \(c.name) で紐づける", kind: .warn) }
        }
    }
}
