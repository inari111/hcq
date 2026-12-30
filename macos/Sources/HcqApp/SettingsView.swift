import HcqKit
import SwiftUI

struct SettingsView: View {
    @Environment(AppEnvironment.self) private var env
    @State private var path = ""
    @State private var overrides = ""

    var body: some View {
        Form {
            TextField("hcq のパス", text: $path, prompt: Text("空ならログインシェルの PATH から探す"))
            VStack(alignment: .leading) {
                Text("追加の環境変数（1 行に KEY=VALUE）")
                TextEditor(text: $overrides)
                    .font(.system(.body, design: .monospaced))
                    .frame(minHeight: 80)
            }
            Text("変更は、次の起動か「hcq serve を再起動」から効く")
                .font(.caption).foregroundStyle(.secondary)
            // 環境変数を直したあと、hc と rex を読めるようになったかをここで確かめる（設計 6.4）
            DiagnosticsView()
        }
        .padding()
        .frame(width: 460)
        .onAppear {
            path = env.settings.hcqPath ?? ""
            overrides = env.settings.environmentOverrides
                .sorted { $0.key < $1.key }
                .map { "\($0.key)=\($0.value)" }
                .joined(separator: "\n")
        }
        .onChange(of: path) { _, _ in commit() }
        .onChange(of: overrides) { _, _ in commit() }
    }

    private func commit() {
        var dict: [String: String] = [:]
        for line in overrides.split(whereSeparator: \.isNewline) {
            guard let eq = line.firstIndex(of: "="), eq != line.startIndex else { continue }
            dict[String(line[..<eq])] = String(line[line.index(after: eq)...])
        }
        env.settings = ServeSettings(hcqPath: path.isEmpty ? nil : path, environmentOverrides: dict)
    }
}
