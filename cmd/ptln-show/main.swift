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

let args = CommandLine.arguments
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
