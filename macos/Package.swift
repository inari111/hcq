// swift-tools-version: 6.0
import PackageDescription

let package = Package(
    name: "Hcq",
    platforms: [.macOS(.v14)],
    targets: [
        .target(name: "HcqKit"),
        .executableTarget(name: "HcqApp", dependencies: ["HcqKit"]),
        .testTarget(name: "HcqKitTests", dependencies: ["HcqKit"], resources: [.copy("Fixtures")]),
    ]
)
