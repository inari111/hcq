import HcqKit
import SwiftUI

/// プランの一覧（app.js:899-920）。
struct PlanListView: View {
    @Environment(AppEnvironment.self) private var env

    var body: some View {
        let app = env.app
        let plans = app.plans
        SidebarList(revealKey: .init(view: .plans, org: app.org, selection: plans.selection, showAll: plans.showAll),
                    ids: plans.plans.map(\.path)) {
            if let text = emptyText(plans) {
                Text(verbatim: text).foregroundStyle(Tint.muted).padding(16)
            }
            ForEach(plans.plans, id: \.path) { row($0) }
        }
    }

    private func emptyText(_ plans: PlansModel) -> String? {
        if let error = plans.loadError { return error }
        if !plans.loaded { return "読み込み中…" } // app.js:903
        return plans.plans.isEmpty ? "## TODO 節のあるプランは無い" : nil // app.js:904
    }

    private func row(_ p: PlanView) -> some View {
        let plans = env.app.plans
        return SidebarRow(title: p.name, sub: PlanLabels.subLine(p), faded: p.finished, selected: p.path == plans.selection) {
            Text(verbatim: PlanLabels.place(p, showOrg: env.app.org == nil)).foregroundStyle(Tint.muted)
            if p.hasTodo {
                Text(verbatim: RequestLabels.bar(done: p.done, total: p.total)).monospaced().foregroundStyle(Tint.muted)
            }
            if p.finished { Tag(text: "完了", kind: .ok) }
            if p.tooMany { Tag(text: "TODO が多い", kind: .warn) }
        }
        .onTapGesture { plans.select(p.path) }
        .id(p.path)
    }
}
