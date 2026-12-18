// swift-tools-version:5.9
// The app itself is Riskwatch.xcodeproj (open it in Xcode). This package
// only compiles the app's plain-Swift parts (models, home rows, API client,
// address tidying) so `swift test` checks them on a Mac or Linux without a tvOS
// simulator. CI runs it in the apple-tv job.
import PackageDescription

let package = Package(
    name: "RiskwatchCore",
    platforms: [.macOS(.v13), .tvOS(.v17)],
    targets: [
        .target(
            name: "RiskwatchCore",
            path: "Riskwatch",
            sources: ["Models.swift", "Rows.swift", "Api.swift"]
        ),
        .testTarget(
            name: "RiskwatchTests",
            dependencies: ["RiskwatchCore"],
            path: "RiskwatchTests"
        ),
    ]
)
