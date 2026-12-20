import HcqKit
import SwiftUI

/// `GET /api/requests` の `hc_error` と `rex_error` を、そのまま出す。
/// ターミナルで起動した `hcq serve` と同じ値になるかを、手で確かめるための欄。
struct DiagnosticsView: View {
    @Environment(AppEnvironment.self) private var env
    @State private var result: Result<RequestsResponse, APIError>?

    var body: some View {
        GroupBox("診断") {
            VStack(alignment: .leading, spacing: 4) {
                switch result {
                case nil:
                    Text(env.api == nil ? "つながるのを待っています" : "読んでいます")
                case .success(let response):
                    row("hc_error", response.hcError)
                    row("rex_error", response.rexError)
                case .failure(let error):
                    Text("読めなかった: \(error.localizedDescription)")
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .task(id: env.api == nil ? 0 : env.serve.generation) { await load() }
    }

    private func row(_ name: String, _ value: String) -> some View {
        HStack(alignment: .firstTextBaseline) {
            Text(name).font(.system(.body, design: .monospaced)).foregroundStyle(.secondary)
            Text(value.isEmpty ? "なし" : value).textSelection(.enabled)
        }
    }

    // つながるたびに 1 回だけ読む。つながっていなければ消す。終了中は読み直さない
    private func load() async {
        guard !env.isTerminating, let api = env.api else {
            result = nil
            return
        }
        do {
            result = .success(try await api.requests(org: nil, all: false))
        } catch {
            result = .failure(error)
        }
    }
}
