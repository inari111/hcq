import SwiftUI

/// 待ち受け（hcq wait）が動いていない org を、見出しの下に赤い帯で出す（app.js:146-152）。
/// 待ち受けは、司令塔が知らせを受け取ってからそのターンを終えるまでのあいだも動いていない。
struct WaitStoppedBanner: View {
    let orgs: [String]

    var body: some View {
        if !orgs.isEmpty {
            Text(verbatim: "待ち受けが動いていない: \(orgs.joined(separator: ", "))（回答は、司令塔の今のターンが終わると届く。司令塔が止まっているなら届かない）")
                .font(.callout)
                .foregroundStyle(Tint.ngText)
                .padding(.horizontal, 16)
                .padding(.vertical, 5)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(Tint.ngBackground)
        }
    }
}
