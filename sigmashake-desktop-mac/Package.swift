// swift-tools-version:5.10
import PackageDescription
import Foundation

let isMASBuild = ProcessInfo.processInfo.environment["MAS_BUILD"] == "1"

let ssfwPackage: Package.Dependency = .package(path: "../sigmashake-framework/generated/swift")
let ssfwProduct: Target.Dependency = .product(name: "SsfwContract", package: "swift")

let package = Package(
    name: "SigmaShakeDesktop",
    platforms: [.macOS(.v14)],
    products: [
        .executable(name: "SigmaShakeDesktop", targets: ["SigmaShakeDesktop"])
    ],
    dependencies: isMASBuild
        ? [ssfwPackage]
        : [
            ssfwPackage,
            .package(url: "https://github.com/sparkle-project/Sparkle", exact: "2.9.2"),
        ],
    targets: [
        .executableTarget(
            name: "SigmaShakeDesktop",
            dependencies: isMASBuild
                ? [ssfwProduct]
                : [
                    ssfwProduct,
                    .product(name: "Sparkle", package: "Sparkle"),
                ],
            path: "Sources/SigmaShakeDesktop"
        ),
        .testTarget(
            name: "SigmaShakeDesktopTests",
            dependencies: ["SigmaShakeDesktop", ssfwProduct],
            path: "Tests/SigmaShakeDesktopTests"
        ),
    ]
)
