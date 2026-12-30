import HcqKit
import SwiftUI

/// 今は、つながりの状態と診断の欄だけを出す。後のタスクが画面を足す。
struct MainWindow: View {
    @Environment(AppEnvironment.self) private var env

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            ConnectionBanner()
            Text(statusText)
                .font(.headline)
            DiagnosticsView()
            Spacer()
        }
        .padding()
        .frame(minWidth: 480, minHeight: 320)
    }

    private var statusText: String {
        switch env.serve.state {
        case .idle: "待機中"
        case .starting: "hcq serve を起動しています"
        case .connected(let c): "hcq serve につながっている（port \(c.port)）"
        case .failed: "hcq serve につながっていない"
        case .stopping: "hcq serve を止めています"
        case .stopped: "hcq serve は止まっている"
        }
    }
}
