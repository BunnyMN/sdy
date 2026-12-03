import Foundation

/// Fixed addresses of the SDY deployment. The app talks to exactly one
/// backend — the same one the web PWA (frontend/) uses.
///
/// A test build may point elsewhere: `SDY_WEB_ORIGIN` (e.g.
/// http://192.168.1.10:3000) and `SDY_API_BASE` as build settings reach the
/// Info.plist keys read below. Both are empty in every build that ships, so
/// the App Store app always talks to e-sdy.mn.
enum AppConfig {
    private static func override(_ key: String) -> URL? {
        guard let raw = Bundle.main.object(forInfoDictionaryKey: key) as? String,
              !raw.trimmingCharacters(in: .whitespaces).isEmpty else { return nil }
        return URL(string: raw)
    }
    static let webOrigin = override("SDYWebOrigin") ?? URL(string: "https://e-sdy.mn")!
    static let apiBase = override("SDYAPIBase") ?? URL(string: "https://e-sdy.mn/api/v1")!
    static let host = webOrigin.host ?? "e-sdy.mn"
    /// The scheme of our own links: https for e-sdy.mn; a test build's server
    /// may be plain http.
    static let linkScheme = webOrigin.scheme?.lowercased() ?? "https"
    /// True in a test build pointed at another server.
    static var isTestServer: Bool { override("SDYAPIBase") != nil }
    static let websiteURL = URL(string: "https://e-sdy.mn")!
    static let privacyURL = URL(string: "https://e-sdy.mn/privacy")!
    static let supportURL = URL(string: "https://e-sdy.mn/support")!
    static let eidAppStoreURL = URL(string: "https://apps.apple.com/mn/search?term=eID%20Mongolia")!
    static let sessionCookieName = "session_token"

    /// Where eID returns the citizen after approving in the eID app. The path is
    /// covered by the applinks entitlement, so it reopens this app.
    static func eidCallbackURL(returnPath: String? = nil) -> String {
        var components = URLComponents(string: "https://e-sdy.mn/auth/eid/callback")!
        var items = [URLQueryItem(name: "app", value: "ios")]
        if let returnPath { items.append(URLQueryItem(name: "return", value: returnPath)) }
        components.queryItems = items
        return components.string!
    }

    static var appVersion: String {
        let info = Bundle.main.infoDictionary
        let version = info?["CFBundleShortVersionString"] as? String ?? "1.0"
        let build = info?["CFBundleVersion"] as? String ?? "1"
        return "\(version) (\(build))"
    }

    /// DEBUG-only: `-SDYFixtures` serves bundled sample JSON instead of the network.
    static var fixturesEnabled: Bool {
        #if DEBUG
        return ProcessInfo.processInfo.arguments.contains("-SDYFixtures")
        #else
        return false
        #endif
    }

    static func launchArgument(_ name: String) -> String? {
        #if DEBUG
        let args = ProcessInfo.processInfo.arguments
        guard let index = args.firstIndex(of: name), index + 1 < args.count else { return nil }
        return args[index + 1]
        #else
        return nil
        #endif
    }
}
