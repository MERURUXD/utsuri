// swift-tools-version: 6.0
import PackageDescription

let package = Package(
    name: "UtsuriTransport",
    platforms: [.macOS(.v14)],
    products: [.library(name: "UtsuriTransport", type: .dynamic, targets: ["UtsuriTransport"])],
    targets: [
        .target(name: "UtsuriTransport"),
        .testTarget(name: "UtsuriTransportTests", dependencies: ["UtsuriTransport"]),
    ]
)
