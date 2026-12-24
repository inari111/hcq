import HcqKit
import SwiftUI

struct ConnectionBanner: View {
    @Environment(AppEnvironment.self) private var env

    var body: some View {
        if case .failed(let message) = env.serve.state {
            VStack(alignment: .leading, spacing: 6) {
                Text("hcq serve が止まった").font(.headline)
                // 失敗の文には標準エラーの末尾が付くので、最初の行だけを出す
                Text(message.split(separator: "\n", maxSplits: 1).first.map(String.init) ?? message)
                ForEach(Array(env.serve.stderrTail.suffix(5).enumerated()), id: \.offset) { _, line in
                    Text(line).font(.system(.caption, design: .monospaced))
                }
                Button("再起動") { Task { await env.serve.restart() } }
            }
            .padding(10)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(Color.red.opacity(0.15), in: RoundedRectangle(cornerRadius: 6))
        } else if env.serve.state == .stopping, env.serve.isWaitingForDeliveries {
            Text("送っている途中の配達を書き終えるのを待っています")
                .padding(10)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(Color.orange.opacity(0.15), in: RoundedRectangle(cornerRadius: 6))
        }
    }
}
