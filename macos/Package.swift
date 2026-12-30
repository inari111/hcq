// swift-tools-version: 6.0
import PackageDescription

let package = Package(
    name: "Hcq",
    platforms: [.macOS(.v14)],
    targets: [
        .target(name: "HcqKit"),
        // AVKit は、import だけではリンクされない。無いと、動画の証跡を出すときに AVPlayerView が見つからず、アプリが落ちる
        .executableTarget(name: "HcqApp", dependencies: ["HcqKit"], linkerSettings: [.linkedFramework("AVKit")]),
        .testTarget(name: "HcqKitTests", dependencies: ["HcqKit"], resources: [.copy("Fixtures")]),
    ]
)
