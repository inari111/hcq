import AVKit
import Combine
import HcqKit
import SwiftUI

/// 証跡 1 つ。画像と動画は画面に出し、どの証跡にも「ブラウザで開く」を置く（app.js:305-314、設計 8.6）。
/// URL には token が付く。読めなかった理由は出さない。理由の文に URL が入ると、token が画面に出るため。
struct EvidenceView: View {
    let name: String
    /// つながっていないときは nil。名前だけを出す
    let url: URL?

    enum Kind { case image, video, other }

    /// app.js:309-310 の拡張子で分ける（大文字小文字は区別しない）。
    static func kind(_ name: String) -> Kind {
        let ext = (name as NSString).pathExtension.lowercased()
        if ["png", "jpg", "jpeg", "gif", "webp"].contains(ext) { return .image }
        if ["mp4", "webm", "mov"].contains(ext) { return .video }
        return .other
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            if let url {
                switch Self.kind(name) {
                case .image: EvidenceImage(url: url)
                case .video: EvidenceVideo(url: url)
                case .other: EmptyView()
                }
            }
            HStack(spacing: 10) {
                Text(verbatim: name)
                if let url {
                    // 既定のブラウザに渡す。HTML の証跡も、ブラウザなら hcq serve の sandbox の CSP が効く（設計 8.6）
                    Button("ブラウザで開く") { NSWorkspace.shared.open(url) }
                        .buttonStyle(.link)
                }
            }
        }
    }
}

/// token 付きの URL を読んで NSImage にする。読めないときは何も出さない（名前と「ブラウザで開く」は残る）。
private struct EvidenceImage: View {
    let url: URL
    @State private var image: NSImage?

    /// ディスクのキャッシュを使わない。token 付きの URL を、ディスクに残さないため
    private static let session = URLSession(configuration: .ephemeral)

    var body: some View {
        // Group ではなく ZStack に付ける。Group の modifier は中の各ビューに付くので、読み込む前の空の Group では
        // .task が動かず、画像がいつまでも出ない
        ZStack {
            if let image {
                Image(nsImage: image)
                    .resizable()
                    .aspectRatio(contentMode: .fit)
                    .frame(maxWidth: image.size.width, maxHeight: 520, alignment: .leading)
                    .overlay(RoundedRectangle(cornerRadius: 8).strokeBorder(Tint.border))
            }
        }
        // 同じ URL なら読み直さない。token は hcq serve を起動し直すと変わるので、そのときは読み直す
        .task(id: url) { image = await Self.load(url) }
    }

    private static func load(_ url: URL) async -> NSImage? {
        guard let (data, response) = try? await session.data(from: url),
              (response as? HTTPURLResponse)?.statusCode == 200 else { return nil }
        return NSImage(data: data)
    }
}

/// 動画は VideoPlayer に token 付きの URL を渡す。AVFoundation で再生できない形式（webm など）は、
/// 「ブラウザで開く」だけにする（設計 8.6）。
private struct EvidenceVideo: View {
    let url: URL
    @State private var player: AVPlayer?
    @State private var item: AVPlayerItem?
    @State private var failed = false

    var body: some View {
        // 画像と同じ理由で ZStack に付ける。空の Group では .onChange も .onDisappear も動かない
        ZStack {
            if let player, let item, !failed {
                VideoPlayer(player: player)
                    .frame(maxWidth: 640, minHeight: 240, maxHeight: 360)
                    .onReceive(item.publisher(for: \.status).receive(on: DispatchQueue.main)) { status in
                        if status == .failed { failed = true }
                    }
            }
        }
        // 同じ項目の読み直しでは作り直さない。再生の位置を保つため（設計 8.5）
        .onChange(of: url, initial: true) {
            let next = AVPlayerItem(url: url)
            item = next
            player = AVPlayer(playerItem: next)
            failed = false
        }
        .onDisappear { player?.pause() }
    }
}
