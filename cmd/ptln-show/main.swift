import AppKit
import WebKit
import UniformTypeIdentifiers

struct Review: Encodable {
    let decision: String
    let comment: String
}

final class Reviewer: NSObject, NSApplicationDelegate, NSWindowDelegate, WKNavigationDelegate {
    let file: URL
    let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 820, height: 600),
                          styleMask: [.titled, .closable, .resizable, .miniaturizable],
                          backing: .buffered, defer: false)
    let comment = NSTextField()
    let approve = NSButton(title: "Approve", target: nil, action: nil)
    let changes = NSButton(title: "Request changes", target: nil, action: nil)
    var answered = false

    let title: String
    let review: Bool
    init(file: URL, title: String, review: Bool) {
        self.file = file
        self.title = title
        self.review = review
    }

    func applicationDidFinishLaunching(_ notification: Notification) {
        let configuration = WKWebViewConfiguration()
        configuration.websiteDataStore = .nonPersistent()
        configuration.defaultWebpagePreferences.allowsContentJavaScript = false
        let web = WKWebView(frame: .zero, configuration: configuration)
        web.navigationDelegate = self
        comment.placeholderString = "Comment (optional)"
        comment.setAccessibilityLabel("Review comment")
        let controls = NSStackView(views: review ? [comment, changes, approve] : [NSView(), approve])
        controls.orientation = .horizontal
        controls.spacing = 10
        approve.target = self
        changes.target = self
        approve.title = review ? "Approve" : "Done"
        approve.action = #selector(approved)
        changes.action = #selector(requestChanges)
        approve.isEnabled = false
        changes.isEnabled = false
        let body = NSView()
        window.contentView = body
        for view in [web, controls] {
            view.translatesAutoresizingMaskIntoConstraints = false
            body.addSubview(view)
        }
        NSLayoutConstraint.activate([
            web.leadingAnchor.constraint(equalTo: body.leadingAnchor),
            web.trailingAnchor.constraint(equalTo: body.trailingAnchor),
            web.topAnchor.constraint(equalTo: body.topAnchor),
            web.bottomAnchor.constraint(equalTo: controls.topAnchor, constant: -12),
            controls.leadingAnchor.constraint(equalTo: body.leadingAnchor, constant: 14),
            controls.trailingAnchor.constraint(equalTo: body.trailingAnchor, constant: -14),
            controls.bottomAnchor.constraint(equalTo: body.bottomAnchor, constant: -12)
        ])
        window.minSize = NSSize(width: 480, height: 300)
        window.level = .floating
        window.appearance = NSAppearance(named: .darkAqua)
        window.title = "Partyline · " + title
        window.delegate = self
        window.center()
        window.makeKeyAndOrderFront(nil)
        NSApp.activate(ignoringOtherApps: true)

        let rules = #"[{"trigger":{"url-filter":"^https?:"},"action":{"type":"block"}},{"trigger":{"url-filter":"^wss?:"},"action":{"type":"block"}},{"trigger":{"url-filter":"^ftp:"},"action":{"type":"block"}}]"#
        WKContentRuleListStore.default().compileContentRuleList(forIdentifier: "PartylineShowLocal",
                                                                encodedContentRuleList: rules) { list, error in
            guard let list else { self.fail(error); return }
            web.configuration.userContentController.add(list)
            let scope = ["html", "htm"].contains(self.file.pathExtension.lowercased())
                ? self.file.deletingLastPathComponent() : self.file
            web.loadFileURL(self.file, allowingReadAccessTo: scope)
        }
    }

    func webView(_ webView: WKWebView, decidePolicyFor action: WKNavigationAction,
                 decisionHandler: @escaping (WKNavigationActionPolicy) -> Void) {
        decisionHandler(action.targetFrame?.isMainFrame == true && action.request.url == file ? .allow : .cancel)
    }

    func webView(_ webView: WKWebView, didFinish navigation: WKNavigation!) {
        approve.isEnabled = true
        changes.isEnabled = true
    }
    func webView(_ webView: WKWebView, didFailProvisionalNavigation navigation: WKNavigation!, withError error: Error) {
        fail(error)
    }
    func webView(_ webView: WKWebView, didFail navigation: WKNavigation!, withError error: Error) { fail(error) }
    func fail(_ error: Error?) {
        FileHandle.standardError.write(Data("Preview failed: \(error?.localizedDescription ?? "WebKit error")\n".utf8))
        finish("error")
    }
    @objc func approved() { finish(review ? "approved" : "closed") }
    @objc func requestChanges() { finish("request_changes") }
    func windowWillClose(_ notification: Notification) { finish(review ? "cancelled" : "closed") }
    func finish(_ decision: String) {
        guard !answered else { return }
        answered = true
        do {
            var data = try JSONEncoder().encode(Review(decision: decision, comment: comment.stringValue))
            data.append(10)
            FileHandle.standardOutput.write(data)
        } catch { exit(1) }
        exit(decision == "error" ? 1 : 0)
    }
}

// Screenshots: the window's web view as a PNG at the path Partyline chose. The report is one JSON
// line on standard output, {"event":"screenshot","path":...} or {"event":"screenshot","error":...}.
func capture(_ web: WKWebView, to path: String, then done: @escaping () -> Void) {
    func report(_ fields: [String: String]) {
        var line = (try? JSONSerialization.data(withJSONObject: fields.merging(["event": "screenshot"]) { a, _ in a })) ?? Data()
        line.append(10)
        FileHandle.standardOutput.write(line)
        done()
    }
    web.takeSnapshot(with: nil) { image, error in
        guard let image, let tiff = image.tiffRepresentation, let bitmap = NSBitmapImageRep(data: tiff),
              let png = bitmap.representation(using: .png, properties: [:]) else {
            report(["error": error?.localizedDescription ?? "the window could not be captured"])
            return
        }
        do {
            try png.write(to: URL(fileURLWithPath: path), options: .atomic)
            report(["path": path])
        } catch {
            report(["error": error.localizedDescription])
        }
    }
}

func appearance(_ scheme: String?) -> NSAppearance? {
    switch scheme {
    case "dark": return NSAppearance(named: .darkAqua)
    case "light": return NSAppearance(named: .aqua)
    default: return nil
    }
}

// Card mode: `ptln-show --card HOSTFILE TITLE [--width N] [--height N] [--scheme light|dark]`.
//
// HOSTFILE is the card's host page, written by Partyline (card_page.go). JavaScript is ON for that
// page, and only here: file, image and HTML previews above keep it off. The card itself is
// untrusted and runs inside the host page in a sandboxed frame. What this window adds to the seal:
//   - the same content rule list as above still blocks every network request;
//   - the main frame may load the host file and nothing else, a subframe may load about:srcdoc
//     and nothing else, and no new window is ever created;
//   - the "partyline" message handler exists in every frame, the card's included, so a message
//     is taken only from the main frame;
//   - WebRTC, which the rule list does not see, is turned off.
// Events from the host page leave as JSON lines on standard output. Partyline writes JSON lines
// to standard input: {"op":"snapshot"} asks the page for the card's answers as they stand,
// {"op":"load"} loads the page file again (Partyline has written the card's next version to it),
// {"op":"screenshot","path":...} captures the window once the card is ready, {"op":"close"} ends
// the window.
// `--offscreen` never shows the window, and ends after twenty seconds at most. With it, `--press ID`
// presses that action once the card is ready and `--probe` asks for the answers instead; either
// prints what the page reported and exits. They exist so the seal can be exercised without a screen.
final class CardViewer: NSObject, NSApplicationDelegate, NSWindowDelegate, WKNavigationDelegate, WKScriptMessageHandler {
    var file: URL
    let title: String
    let size: NSSize
    let offscreen: Bool
    let press: String?
    let probes: Bool
    let settle: Double
    var web: WKWebView!
    var window: NSWindow!
    var probed = false
    var ready = false
    var shot: String?   // where a screenshot is wanted, once the card is ready
    let scheme: String?

    init(file: URL, title: String, size: NSSize, offscreen: Bool, press: String?, probes: Bool, settle: Double, scheme: String?) {
        self.scheme = scheme
        self.file = file
        self.title = title
        self.size = size
        self.offscreen = offscreen
        self.press = press
        self.probes = probes
        self.settle = settle
    }

    func applicationDidFinishLaunching(_ notification: Notification) {
        let configuration = WKWebViewConfiguration()
        configuration.websiteDataStore = .nonPersistent()
        configuration.defaultWebpagePreferences.allowsContentJavaScript = true
        configuration.userContentController.add(self, name: "partyline")
        // WebRTC is not a request the content rule list sees: a peer connection sends packets to
        // an address the page chooses. Turn it off for this web view where WebKit lets us, and
        // take the constructors away in every frame before any page script runs.
        if configuration.preferences.responds(to: NSSelectorFromString("_setPeerConnectionEnabled:")) {
            configuration.preferences.setValue(false, forKey: "peerConnectionEnabled")
        }
        let noPeers = "['RTCPeerConnection','webkitRTCPeerConnection','RTCDataChannel','RTCIceTransport'].forEach(function(n){try{Object.defineProperty(window,n,{value:undefined,writable:false,configurable:false})}catch(e){}});"
        configuration.userContentController.addUserScript(WKUserScript(source: noPeers, injectionTime: .atDocumentStart, forMainFrameOnly: false))
        window = NSWindow(contentRect: NSRect(origin: .zero, size: size),
                          styleMask: [.titled, .closable, .resizable, .miniaturizable],
                          backing: .buffered, defer: false)
        web = WKWebView(frame: NSRect(origin: .zero, size: size), configuration: configuration)
        web.navigationDelegate = self
        web.autoresizingMask = [.width, .height]
        window.contentView = web
        window.minSize = NSSize(width: 360, height: 240)
        window.title = "Partyline · " + title
        window.delegate = self
        window.appearance = appearance(scheme)
        if !offscreen {
            window.level = .floating
            window.center()
            window.makeKeyAndOrderFront(nil)
            NSApp.activate(ignoringOtherApps: true)
        } else {
            DispatchQueue.main.asyncAfter(deadline: .now() + 20) { self.fail("the card page did not finish in time") }
        }
        let rules = #"[{"trigger":{"url-filter":"^https?:"},"action":{"type":"block"}},{"trigger":{"url-filter":"^wss?:"},"action":{"type":"block"}},{"trigger":{"url-filter":"^ftp:"},"action":{"type":"block"}}]"#
        WKContentRuleListStore.default().compileContentRuleList(forIdentifier: "PartylineShowLocal",
                                                                encodedContentRuleList: rules) { list, error in
            guard let list else { self.fail(error?.localizedDescription ?? "WebKit error"); return }
            self.web.configuration.userContentController.add(list)
            self.web.loadFileURL(self.file, allowingReadAccessTo: self.file)
            self.listen()
        }
    }

    // listen reads Partyline's commands, one JSON object a line.
    func listen() {
        var buffer = Data()
        FileHandle.standardInput.readabilityHandler = { handle in
            let data = handle.availableData
            if data.isEmpty || buffer.count > 1 << 20 { handle.readabilityHandler = nil; return }
            buffer.append(data)
            while let end = buffer.firstIndex(of: 10) {
                let line = buffer.subdata(in: buffer.startIndex..<end)
                buffer.removeSubrange(buffer.startIndex...end)
                DispatchQueue.main.async { self.command(line) }
            }
        }
    }
    func command(_ line: Data) {
        guard let op = try? JSONSerialization.jsonObject(with: line) as? [String: String] else { return }
        switch op["op"] {
        case "snapshot":
            web.evaluateJavaScript("partylineHost.snapshot(); null", completionHandler: nil)
        case "load":
            if let title = op["title"] { window.title = "Partyline · " + title }
            probed = false
            ready = false
            web.loadFileURL(file, allowingReadAccessTo: file)
        case "screenshot":
            guard let path = op["path"], path.hasPrefix("/") else { return }
            if let scheme = op["scheme"], !scheme.isEmpty { window.appearance = appearance(scheme) }
            shot = path
            if ready { shoot() }
        case "close":
            exit(0)
        default:
            break
        }
    }

    func webView(_ webView: WKWebView, decidePolicyFor action: WKNavigationAction,
                 decisionHandler: @escaping (WKNavigationActionPolicy) -> Void) {
        guard let frame = action.targetFrame, let url = action.request.url else { decisionHandler(.cancel); return }
        if frame.isMainFrame {
            decisionHandler(url == file ? .allow : .cancel)
        } else {
            decisionHandler(url.absoluteString == "about:srcdoc" ? .allow : .cancel)
        }
    }
    func webView(_ webView: WKWebView, didFailProvisionalNavigation navigation: WKNavigation!, withError error: Error) {
        fail(error.localizedDescription)
    }

    func userContentController(_ controller: WKUserContentController, didReceive message: WKScriptMessage) {
        guard message.frameInfo.isMainFrame,
              let text = message.body as? String, text.utf8.count <= 1 << 20, !text.contains("\n"),
              let object = try? JSONSerialization.jsonObject(with: Data(text.utf8)) as? [String: Any],
              let event = object["event"] as? String else { return }
        guard ["ready", "result", "closed", "kept"].contains(event) else { return }
        FileHandle.standardOutput.write(Data((text + "\n").utf8))
        switch event {
        case "result", "closed":
            exit(0)
        case "kept":
            if probes { exit(0) }
        case "ready":
            ready = true
            if shot != nil { shoot() }
            if (probes || press != nil) && !probed {
                probed = true
                DispatchQueue.main.asyncAfter(deadline: .now() + settle) { self.probe() }
            }
        default:
            break
        }
    }

    // shoot captures the window once the card has had a moment to lay itself out.
    func shoot() {
        guard let path = shot else { return }
        shot = nil
        DispatchQueue.main.asyncAfter(deadline: .now() + settle) {
            capture(self.web, to: path) {}
        }
    }

    func probe() {
        guard let press, let quoted = try? JSONEncoder().encode(press), let id = String(data: quoted, encoding: .utf8) else {
            web.evaluateJavaScript("partylineHost.snapshot(); null") { _, error in
                if let error { self.fail(error.localizedDescription) }
            }
            return
        }
        // The host page counts only a press the person made (event.isTrusted), so the action is
        // pressed with the mouse, at the middle of its button, not with a script's click().
        let locate = "(function(){var b=Array.prototype.filter.call(document.querySelectorAll('button[data-action]'),function(b){return b.getAttribute('data-action')===\(id)})[0];if(!b)return 'no such action';b.scrollIntoView({block:'center'});var r=b.getBoundingClientRect();return [r.left+r.width/2,r.top+r.height/2]})()"
        web.evaluateJavaScript(locate) { value, error in
            if let error { self.fail(error.localizedDescription); return }
            if let text = value as? String { self.fail(text); return }
            guard let point = value as? [Double], point.count == 2 else { self.fail("the action's button was not found"); return }
            self.click(NSPoint(x: point[0], y: point[1]))
        }
    }

    // click presses and releases the mouse at a point of the page, in page coordinates.
    func click(_ point: NSPoint) {
        let inView = web.isFlipped ? point : NSPoint(x: point.x, y: web.bounds.height - point.y)
        let location = web.convert(inView, to: nil)
        for type in [NSEvent.EventType.leftMouseDown, .leftMouseUp] {
            guard let event = NSEvent.mouseEvent(with: type, location: location, modifierFlags: [], timestamp: ProcessInfo.processInfo.systemUptime,
                                                 windowNumber: window.windowNumber, context: nil, eventNumber: 0, clickCount: 1,
                                                 pressure: type == .leftMouseDown ? 1 : 0) else { fail("the press could not be made"); return }
            if type == .leftMouseDown { web.mouseDown(with: event) } else { web.mouseUp(with: event) }
        }
    }

    func fail(_ text: String) {
        FileHandle.standardError.write(Data("Card failed: \(text)\n".utf8))
        exit(1)
    }
    func windowWillClose(_ notification: Notification) { exit(0) }
}

func cardMain(_ args: [String]) -> Never {
    var rest = Array(args.dropFirst(2))
    var options: [String: String] = [:]
    var flags = Set<String>()
    var positional: [String] = []
    while !rest.isEmpty {
        let word = rest.removeFirst()
        switch word {
        case "--width", "--height", "--press", "--settle", "--scheme":
            guard !rest.isEmpty else { cardUsage() }
            options[word] = rest.removeFirst()
        case "--offscreen", "--probe":
            flags.insert(word)
        default:
            positional.append(word)
        }
    }
    guard positional.count == 2 else { cardUsage() }
    let file = URL(fileURLWithPath: positional[0]).standardizedFileURL.resolvingSymlinksInPath()
    guard (try? file.resourceValues(forKeys: [.isRegularFileKey]).isRegularFile) == true,
          FileManager.default.isReadableFile(atPath: file.path),
          ["html", "htm"].contains(file.pathExtension.lowercased()) else {
        FileHandle.standardError.write(Data("Expected a readable card page.\n".utf8))
        exit(2)
    }
    let width = min(max(Double(options["--width"] ?? "") ?? 754, 320), 2400)
    let height = min(max(Double(options["--height"] ?? "") ?? 600, 200), 4000)
    let offscreen = flags.contains("--offscreen")
    let app = NSApplication.shared
    app.setActivationPolicy(offscreen ? .prohibited : .regular)
    let viewer = CardViewer(file: file, title: positional[1], size: NSSize(width: width, height: height),
                            offscreen: offscreen, press: offscreen ? options["--press"] : nil,
                            probes: offscreen && flags.contains("--probe"),
                            settle: (Double(options["--settle"] ?? "") ?? 600) / 1000, scheme: options["--scheme"])
    app.delegate = viewer
    app.run()
    exit(0)
}

func cardUsage() -> Never {
    FileHandle.standardError.write(Data("Usage: ptln-show --card PAGE TITLE [--width N] [--height N] [--scheme light|dark] [--offscreen [--press ID | --probe] [--settle MS]]\n".utf8))
    exit(2)
}

// App mode: `ptln-show --app URL TITLE [--width N] [--height N] [--scheme light|dark] [--screenshot PNG]`.
//
// The person's own app, running on this machine, in a window of its own with normal web features.
// It is not a card and has no bridge. URL is http://127.0.0.1:PORT, http://localhost:PORT or
// http://[::1]:PORT (Partyline checks it first, and it is checked again here). Nothing leaves the
// machine: the navigation policy refuses every address that is not loopback, redirects included,
// and the content rule list blocks every request to any other host.
func loopback(_ url: URL?) -> Bool {
    guard let url, let parts = URLComponents(url: url, resolvingAgainstBaseURL: false),
          let scheme = parts.scheme?.lowercased(), scheme == "http" || scheme == "https",
          parts.user == nil, parts.password == nil, let host = parts.host?.lowercased() else { return false }
    return host == "127.0.0.1" || host == "localhost" || host == "::1" || host == "[::1]"
}

let appRules: String = {
    // Block every remote scheme, then let loopback through. The host must come straight after the
    // two slashes and end at a port or the path, so user@host forms never match.
    var rules = [#"{"trigger":{"url-filter":"^https?:"},"action":{"type":"block"}}"#,
                 #"{"trigger":{"url-filter":"^wss?:"},"action":{"type":"block"}}"#,
                 #"{"trigger":{"url-filter":"^ftp:"},"action":{"type":"block"}}"#]
    for scheme in ["https?", "wss?"] {
        for host in [#"127\\.0\\.0\\.1"#, "localhost", #"\\[::1\\]"#] {
            rules.append(#"{"trigger":{"url-filter":"^"# + scheme + "://" + host + #"(:[0-9]+)?/"},"action":{"type":"ignore-previous-rules"}}"#)
        }
    }
    return "[" + rules.joined(separator: ",") + "]"
}()

final class AppViewer: NSObject, NSApplicationDelegate, NSWindowDelegate, WKNavigationDelegate, WKUIDelegate {
    let address: URL
    let title: String
    let size: NSSize
    let offscreen: Bool
    let settle: Double
    var web: WKWebView!
    var window: NSWindow!
    var shot: String?
    let scheme: String?

    init(address: URL, title: String, size: NSSize, offscreen: Bool, settle: Double, shot: String?, scheme: String?) {
        self.shot = shot
        self.scheme = scheme
        self.address = address
        self.title = title
        self.size = size
        self.offscreen = offscreen
        self.settle = settle
    }

    func applicationDidFinishLaunching(_ notification: Notification) {
        let configuration = WKWebViewConfiguration()
        configuration.websiteDataStore = .nonPersistent()
        window = NSWindow(contentRect: NSRect(origin: .zero, size: size),
                          styleMask: [.titled, .closable, .resizable, .miniaturizable],
                          backing: .buffered, defer: false)
        web = WKWebView(frame: NSRect(origin: .zero, size: size), configuration: configuration)
        web.navigationDelegate = self
        web.uiDelegate = self
        web.autoresizingMask = [.width, .height]
        window.contentView = web
        window.minSize = NSSize(width: 360, height: 240)
        window.title = "Partyline · " + title
        window.delegate = self
        window.appearance = appearance(scheme)
        if !offscreen {
            window.center()
            window.makeKeyAndOrderFront(nil)
            NSApp.activate(ignoringOtherApps: true)
        } else {
            DispatchQueue.main.asyncAfter(deadline: .now() + 20) { self.fail("the app did not load in time") }
        }
        WKContentRuleListStore.default().compileContentRuleList(forIdentifier: "PartylineShowApp",
                                                                encodedContentRuleList: appRules) { list, error in
            guard let list else { self.fail(error?.localizedDescription ?? "WebKit error"); return }
            self.web.configuration.userContentController.add(list)
            self.web.load(URLRequest(url: self.address))
        }
    }

    func webView(_ webView: WKWebView, decidePolicyFor action: WKNavigationAction,
                 decisionHandler: @escaping (WKNavigationActionPolicy) -> Void) {
        let url = action.request.url
        guard let frame = action.targetFrame else {
            // A link that asks for a new window opens here instead, if it stays on this machine.
            decisionHandler(.cancel)
            if loopback(url) { webView.load(action.request) }
            return
        }
        let blank = !frame.isMainFrame && (url?.absoluteString == "about:blank" || url?.absoluteString == "about:srcdoc")
        decisionHandler(loopback(url) || blank ? .allow : .cancel)
    }
    func webView(_ webView: WKWebView, createWebViewWith configuration: WKWebViewConfiguration,
                 for action: WKNavigationAction, windowFeatures: WKWindowFeatures) -> WKWebView? { nil }
    func webView(_ webView: WKWebView, didFinish navigation: WKNavigation!) {
        FileHandle.standardOutput.write(Data("{\"event\":\"ready\"}\n".utf8))
        DispatchQueue.main.asyncAfter(deadline: .now() + settle) {
            guard let path = self.shot else { if self.offscreen { exit(0) }; return }
            self.shot = nil
            capture(self.web, to: path) { if self.offscreen { exit(0) } }
        }
    }
    func webView(_ webView: WKWebView, didFailProvisionalNavigation navigation: WKNavigation!, withError error: Error) {
        // A refused navigation is not a failure of the window; a first load that fails is.
        if webView.url == nil { fail(error.localizedDescription) }
    }
    func fail(_ text: String) {
        FileHandle.standardError.write(Data("App preview failed: \(text)\n".utf8))
        exit(1)
    }
    func windowWillClose(_ notification: Notification) { exit(0) }
}

func appMain(_ args: [String]) -> Never {
    var rest = Array(args.dropFirst(2))
    var options: [String: String] = [:]
    var offscreen = false
    var positional: [String] = []
    while !rest.isEmpty {
        let word = rest.removeFirst()
        switch word {
        case "--width", "--height", "--settle", "--scheme", "--screenshot":
            guard !rest.isEmpty else { appUsage() }
            options[word] = rest.removeFirst()
        case "--offscreen":
            offscreen = true
        default:
            positional.append(word)
        }
    }
    guard positional.count == 2 else { appUsage() }
    guard let address = URL(string: positional[0]), loopback(address), address.scheme?.lowercased() == "http",
          URLComponents(url: address, resolvingAgainstBaseURL: false)?.port != nil else {
        FileHandle.standardError.write(Data("Expected http://127.0.0.1:PORT, http://localhost:PORT or http://[::1]:PORT.\n".utf8))
        exit(2)
    }
    let width = min(max(Double(options["--width"] ?? "") ?? 1100, 320), 2400)
    let height = min(max(Double(options["--height"] ?? "") ?? 760, 200), 4000)
    let app = NSApplication.shared
    app.setActivationPolicy(offscreen ? .prohibited : .regular)
    let viewer = AppViewer(address: address, title: positional[1], size: NSSize(width: width, height: height),
                           offscreen: offscreen, settle: (Double(options["--settle"] ?? "") ?? 600) / 1000,
                           shot: options["--screenshot"], scheme: options["--scheme"])
    app.delegate = viewer
    app.run()
    exit(0)
}

func appUsage() -> Never {
    FileHandle.standardError.write(Data("Usage: ptln-show --app URL TITLE [--width N] [--height N] [--scheme light|dark] [--screenshot PNG] [--offscreen [--settle MS]]\n".utf8))
    exit(2)
}

let args = CommandLine.arguments
if args.count > 1 && args[1] == "--card" { cardMain(args) }
if args.count > 1 && args[1] == "--app" { appMain(args) }
guard args.count == 3 || (args.count == 4 && args[3] == "--review") else {
    FileHandle.standardError.write(Data("Usage: ptln-show FILE TITLE [--review]\n".utf8))
    exit(2)
}
let file = URL(fileURLWithPath: CommandLine.arguments[1]).standardizedFileURL.resolvingSymlinksInPath()
guard (try? file.resourceValues(forKeys: [.isRegularFileKey]).isRegularFile) == true,
      FileManager.default.isReadableFile(atPath: file.path),
      let type = UTType(filenameExtension: file.pathExtension),
      type.conforms(to: .image) || type.conforms(to: .html) else {
    FileHandle.standardError.write(Data("Expected a readable image or HTML file.\n".utf8))
    exit(2)
}
let app = NSApplication.shared
app.setActivationPolicy(.regular)
let delegate = Reviewer(file: file, title: args[2], review: args.count == 4)
app.delegate = delegate
app.run()
