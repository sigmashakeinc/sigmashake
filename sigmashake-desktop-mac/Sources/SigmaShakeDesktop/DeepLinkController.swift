import Foundation

@MainActor
final class DeepLinkController: DeepLinkHandling {
    private var pendingFileOpens: [String] = []

    func handle(url: URL) {
        Log.line("open-url received: \(url.absoluteString)")

        if url.isFileURL {
            let p = url.path
            guard p.hasSuffix(".rules") else {
                Log.line("open-url ignoring non-.rules file: \(p)")
                return
            }
            pendingFileOpens.append(p)
            flushPendingFileOpens()
            return
        }

        if url.scheme == "sigmashake" {
            if AppContext.shared.supervisor?.handles != nil, WizardStateStore.isComplete() {
                AppContext.shared.windows?.showMain(path: "")
            }
        }
    }

    func flushPendingFileOpens() {
        guard AppContext.shared.supervisor?.handles != nil else { return }
        guard WizardStateStore.isComplete() else { return }

        while !pendingFileOpens.isEmpty {
            let p = pendingFileOpens.removeFirst()
            let encoded = p.addingPercentEncoding(withAllowedCharacters: .urlQueryValueAllowed) ?? p
            let target = "/plugins/workspace/?openFile=\(encoded)"
            Log.line("open-url routing to \(target)")
            AppContext.shared.windows?.showMain(path: target)
        }
    }
}

extension CharacterSet {
    static let urlQueryValueAllowed: CharacterSet = {
        CharacterSet(
            charactersIn:
                "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_.!~*'()")
    }()
}
