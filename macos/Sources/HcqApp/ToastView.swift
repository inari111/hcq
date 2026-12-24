import HcqKit
import SwiftUI

/// 画面の下に出す短い知らせ（app.css:96-98 の #toast）。消すのは ToastCenter が決める。
struct ToastView: View {
    let toasts: ToastCenter

    var body: some View {
        if let message = toasts.message {
            Text(verbatim: message)
                .padding(.horizontal, 16)
                .padding(.vertical, 6)
                .foregroundStyle(Color(nsColor: .windowBackgroundColor))
                .background(Color.primary.opacity(0.92), in: RoundedRectangle(cornerRadius: 8))
                .padding(.bottom, 16)
                .padding(.horizontal, 24)
                // 下の画面のクリックを邪魔しない（app.css:97 の pointer-events: none）
                .allowsHitTesting(false)
                .accessibilityAddTraits(.updatesFrequently)
        }
    }
}
