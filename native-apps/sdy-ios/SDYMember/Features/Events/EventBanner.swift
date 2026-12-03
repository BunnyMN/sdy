import SwiftUI
import UIKit

/// An event's picture (events 1.10.0). Fetched with the session like every
/// other API call, kept in memory per event and version.
///
/// Drawn whole, never cropped: the picture is fitted over a blurred, filled
/// copy of itself, so a square poster and a wide photo both read well in the
/// same frame.
struct EventBanner: View {
    let eventID: String
    let version: Double
    var height: CGFloat = 180
    @State private var image: UIImage?
    @State private var failed = false

    var body: some View {
        // A picture that cannot be fetched leaves no empty frame behind.
        if failed { EmptyView() } else { frame }
    }

    private var frame: some View {
        ZStack {
            Rectangle().fill(Color.black)
            if let image {
                Image(uiImage: image).resizable().scaledToFill()
                    .blur(radius: 28).opacity(0.55)
                    .frame(height: height).clipped()
                Image(uiImage: image).resizable().scaledToFit()
                    .frame(height: height)
                    .transition(.opacity)
            } else {
                ProgressView().tint(.white.opacity(0.6))
            }
        }
        .frame(maxWidth: .infinity)
        .frame(height: height)
        .clipped()
        .accessibilityHidden(true)
        .task(id: "\(eventID)-\(Int64(version))") { await load() }
    }

    private func load() async {
        let key = "\(eventID)-\(Int64(version))" as NSString
        if let cached = BannerCache.shared.object(forKey: key) {
            image = cached
            return
        }
        failed = false
        guard let data = try? await APIClient.shared.eventBanner(eventID, version: version),
              let picture = UIImage(data: data) else {
            if !Task.isCancelled { failed = true }
            return
        }
        // Cost is the drawn bitmap, not the compressed file.
        let pixels = Int(picture.size.width * picture.scale * picture.size.height * picture.scale)
        BannerCache.shared.setObject(picture, forKey: key, cost: max(pixels * 4, data.count))
        withAnimation(.easeOut(duration: 0.2)) { image = picture }
    }
}

enum BannerCache {
    static let shared: NSCache<NSString, UIImage> = {
        let cache = NSCache<NSString, UIImage>()
        cache.totalCostLimit = 40 << 20
        return cache
    }()
}
