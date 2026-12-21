import AppKit
@preconcurrency import UserNotifications

@MainActor
final class NotificationController: NotificationControlling {
    private var onActivate: ((String) -> Void)?

    private var delegate: SSDNotifyDelegate?

    @MainActor static var currentDelegate: () -> UNUserNotificationCenterDelegate? = {
        UNUserNotificationCenter.current().delegate
    }

    @MainActor static var setDelegate: (UNUserNotificationCenterDelegate) -> Void = { d in
        UNUserNotificationCenter.current().delegate = d
    }

    @MainActor static var requestAuth: () -> Void = {
        UNUserNotificationCenter.current()
            .requestAuthorization(options: [.alert, .sound, .badge]) { _, _ in }
    }

    @MainActor static var addRequest: (UNNotificationRequest) -> Void = { request in
        let identifier = request.identifier
        UNUserNotificationCenter.current().add(request) { error in
            if let error {
                Log.line("notify(\(identifier)) add failed: \(error.localizedDescription)")
                return
            }
            DispatchQueue.main.async {
                MainActor.assumeIsolated { NotificationController.observeDelivery(identifier: identifier) }
            }
        }
    }

    @MainActor static var deliveredIdentifiers: (@escaping ([String]) -> Void) -> Void = { done in
        UNUserNotificationCenter.current().getDeliveredNotifications { list in
            done(list.map { $0.request.identifier })
        }
    }

    @MainActor static var scheduleDeliveryCheck: (TimeInterval, @escaping @MainActor () -> Void) -> Void =
        NotificationController.scheduleOnMainQueue

    @MainActor static func scheduleOnMainQueue(_ delay: TimeInterval, _ work: @escaping @MainActor () -> Void) {
        DispatchQueue.main.asyncAfter(deadline: .now() + delay) { MainActor.assumeIsolated { work() } }
    }

    @MainActor static var evidenceLogLine: (String) -> Void = NotificationController.writeEvidenceLine

    @MainActor static func writeEvidenceLine(_ line: String) { Log.line(line) }

    static let deliveryCheckRetries = 5
    static let deliveryCheckDelay: TimeInterval = 0.4

    @MainActor static func observeDelivery(identifier: String, attempt: Int = 0) {
        guard AttentionEvidenceLog.isAttentionIdentifier(identifier) else { return }
        deliveredIdentifiers { listed in
            DispatchQueue.main.async {
                MainActor.assumeIsolated {
                    if listed.contains(identifier) || attempt >= deliveryCheckRetries {
                        logDelivery(
                            AttentionEvidenceLog.deliveredLine(identifier: identifier, listed: listed),
                            identifier: identifier)
                    } else {
                        scheduleDeliveryCheck(deliveryCheckDelay) {
                            observeDelivery(identifier: identifier, attempt: attempt + 1)
                        }
                    }
                }
            }
        }
    }

    @MainActor private static var loggedDelivery: [String: String] = [:]

    @MainActor private static func logDelivery(_ line: String, identifier: String) {
        if loggedDelivery[identifier] == line { return }
        loggedDelivery[identifier] = line
        evidenceLogLine(line)
    }

    @MainActor static func pruneDeliveryLog(keeping live: Set<String>) {
        loggedDelivery = loggedDelivery.filter { live.contains($0.key) }
    }

    @MainActor static func resetDeliveryLog() {
        loggedDelivery.removeAll()
    }

    static func resolveIdentifier(_ identifier: String) -> String {
        identifier.isEmpty ? UUID().uuidString : identifier
    }

    static func makeContent(
        title: String, body: String, subtitle: String?, silent: Bool
    ) -> UNMutableNotificationContent {
        let content = UNMutableNotificationContent()
        content.title = title
        if !body.isEmpty { content.body = body }
        if let subtitle, !subtitle.isEmpty { content.subtitle = subtitle }
        content.sound = silent ? nil : UNNotificationSound.default
        return content
    }

    func installHandler(onActivate: @escaping (String) -> Void) {
        self.onActivate = onActivate

        if NotificationController.currentDelegate() == nil {
            let d = SSDNotifyDelegate { [weak self] identifier in
                self?.onActivate?(identifier)
            }
            delegate = d
            NotificationController.setDelegate(d)
        }

        NotificationController.requestAuth()
    }

    func notify(identifier: String, title: String, body: String, subtitle: String?, silent: Bool) {
        let content = NotificationController.makeContent(
            title: title, body: body, subtitle: subtitle, silent: silent)
        let id = NotificationController.resolveIdentifier(identifier)
        let request = UNNotificationRequest(identifier: id, content: content, trigger: nil)
        NotificationController.addRequest(request)
    }

}

final class SSDNotifyDelegate: NSObject, UNUserNotificationCenterDelegate {
    let onActivate: (String) -> Void

    init(onActivate: @escaping (String) -> Void) {
        self.onActivate = onActivate
    }

    func routeActivation(identifier: String) {
        let cb = onActivate
        DispatchQueue.main.async { cb(identifier) }
    }

    static var foregroundPresentationOptions: UNNotificationPresentationOptions { [.banner, .sound] }

    func userNotificationCenter(
        _ center: UNUserNotificationCenter,
        didReceive response: UNNotificationResponse,
        withCompletionHandler completionHandler: @escaping () -> Void
    ) {
        routeActivation(identifier: response.notification.request.identifier)
        completionHandler()
    }

    func userNotificationCenter(
        _ center: UNUserNotificationCenter,
        willPresent notification: UNNotification,
        withCompletionHandler completionHandler: @escaping (UNNotificationPresentationOptions) -> Void
    ) {
        completionHandler(SSDNotifyDelegate.foregroundPresentationOptions)
    }
}
