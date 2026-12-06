import UserNotifications
import Foundation

// No notification payload can choose a relay or credential. Only opted-in keychain accounts are used.
final class NotificationService: UNNotificationServiceExtension {
  private let guardLock = NSLock()
  private var handler: ((UNNotificationContent) -> Void)?
  private var content: UNNotificationContent?
  private var session: URLSession?
  private var ended = false
  private var deadline = Date.distantPast

  override func didReceive(_ request: UNNotificationRequest,
    withContentHandler contentHandler: @escaping (UNNotificationContent) -> Void) {
    guardLock.lock()
    handler = contentHandler; content = request.content; deadline = Date().addingTimeInterval(20)
    guardLock.unlock()
    DispatchQueue.global(qos: .utility).async { [self] in
      defer { finish() }
      do {
        for machine in try SharedMailbox.accounts() {
          guard active() else { return }
          try? drain(machine)
        }
      } catch { /* Keep the generic alert; the next app open retries. */ }
    }
  }
  override func serviceExtensionTimeWillExpire() { finish() }
  private func active() -> Bool {
    guardLock.lock(); defer { guardLock.unlock() }
    return !ended && Date() < deadline
  }
  private func finish() {
    guardLock.lock()
    if ended { guardLock.unlock(); return }
    ended = true
    let deliver = handler, notification = content, pending = session
    handler = nil; session = nil
    guardLock.unlock()
    pending?.invalidateAndCancel()
    if let deliver, let notification { deliver(notification) }
  }
  private func drain(_ machine: String) throws {
    guard let raw = try SharedMailbox.get(machine),
      let setting = try JSONSerialization.jsonObject(with: Data(raw.utf8)) as? [String: Any],
      setting["on"] as? Bool == true, let phone = setting["phone"] as? String,
      let token = setting["token"] as? String, token.range(of: "^[a-f0-9]{64}$", options: .regularExpression) != nil,
      let relay = setting["relay"] as? String, let origin = URLComponents(string: relay),
      origin.scheme == "https", origin.host != nil, origin.user == nil, origin.password == nil,
      origin.query == nil, origin.fragment == nil, origin.path.isEmpty else { return }
    let folder = try SharedMailbox.directory(machine, phone)
    try SharedMailbox.locked(folder) {
      // Recheck opt-in after acquiring the lock; unpair/off may have won the race.
      guard active(), try SharedMailbox.get(machine) == raw else { return }
      var position = try SharedMailbox.position(folder)
      let files = try SharedMailbox.fm.contentsOfDirectory(at: folder, includingPropertiesForKeys: nil)
        .filter { $0.pathExtension == "json" }.sorted { $0.lastPathComponent < $1.lastPathComponent }
      for file in files {
        let batch = try JSONDecoder().decode(MailboxBatch.self, from: Data(contentsOf: file))
        position = try batch.position(after: position)
      }
      while active() {
        let data = try post(relay + "/mailbox/list", ["id": machine, "phone": phone, "token": token, "after": position])
        let batch = try JSONDecoder().decode(MailboxBatch.self, from: data)
        let next = try batch.position(after: position)
        if next > position {
          let file = folder.appendingPathComponent(String(format: "%016lld.json", next))
          try SharedMailbox.write(try JSONEncoder().encode(batch), file)
        }
        guard active() else { return }
        if next > batch.ack {
          _ = try post(relay + "/mailbox/ack", ["id": machine, "phone": phone, "token": token, "seq": next])
        }
        if next >= batch.high { return }
        position = next
      }
    }
  }
  private func post(_ address: String, _ body: [String: Any]) throws -> Data {
    guard active(), let url = URL(string: address) else { throw SharedMailbox.failure }
    let receiver = MailboxResponse()
    let config = URLSessionConfiguration.ephemeral
    config.urlCache = nil; config.httpCookieStorage = nil; config.urlCredentialStorage = nil
    config.timeoutIntervalForRequest = min(5, max(0.1, deadline.timeIntervalSinceNow))
    config.timeoutIntervalForResource = config.timeoutIntervalForRequest
    let connection = URLSession(configuration: config, delegate: receiver, delegateQueue: nil)
    guardLock.lock()
    if ended { guardLock.unlock(); connection.invalidateAndCancel(); throw SharedMailbox.failure }
    session = connection; guardLock.unlock()
    defer { connection.invalidateAndCancel() }
    var request = URLRequest(url: url)
    request.httpMethod = "POST"; request.setValue("application/json", forHTTPHeaderField: "Content-Type")
    request.httpBody = try JSONSerialization.data(withJSONObject: body)
    connection.dataTask(with: request).resume()
    guard receiver.done.wait(timeout: .now() + max(0, deadline.timeIntervalSinceNow)) == .success,
      receiver.ok, active() else { throw SharedMailbox.failure }
    return receiver.body
  }
}

// Stream-bound response bytes; no redirects, cache, cookies, logs or persisted credentials.
private final class MailboxResponse: NSObject, URLSessionDataDelegate {
  let done = DispatchSemaphore(value: 0)
  var body = Data()
  var ok = false
  func urlSession(_ session: URLSession, task: URLSessionTask,
    willPerformHTTPRedirection response: HTTPURLResponse, newRequest request: URLRequest,
    completionHandler: @escaping (URLRequest?) -> Void) { completionHandler(nil) }
  func urlSession(_ session: URLSession, dataTask: URLSessionDataTask, didReceive response: URLResponse,
    completionHandler: @escaping (URLSession.ResponseDisposition) -> Void) {
    ok = (response as? HTTPURLResponse)?.statusCode == 200 && response.expectedContentLength <= 524288
    completionHandler(ok ? .allow : .cancel)
  }
  func urlSession(_ session: URLSession, dataTask: URLSessionDataTask, didReceive data: Data) {
    guard body.count + data.count <= 524288 else { ok = false; dataTask.cancel(); return }
    body.append(data)
  }
  func urlSession(_ session: URLSession, task: URLSessionTask, didCompleteWithError error: Error?) {
    ok = ok && error == nil; done.signal()
  }
}
