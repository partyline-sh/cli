import ExpoModulesCore
import Darwin

public class MailboxFilesModule: Module {
  public func definition() -> ModuleDefinition {
    Name("MailboxFiles")
    AsyncFunction("deliveryGet") { (machine: String) in try SharedMailbox.get(machine) }
    AsyncFunction("deliverySet") { (machine: String, raw: String) in
      // Off waits for in-flight extension work before returning.
      if let old = try SharedMailbox.get(machine),
        let setting = try JSONSerialization.jsonObject(with: Data(old.utf8)) as? [String: Any],
        let phone = setting["phone"] as? String {
        let folder = try SharedMailbox.directory(machine, phone)
        try SharedMailbox.locked(folder) { try SharedMailbox.set(machine, raw) }
      } else { try SharedMailbox.set(machine, raw) }
    }
    AsyncFunction("deliveryForget") { (machine: String) in
      if let raw = try SharedMailbox.get(machine),
        let setting = try JSONSerialization.jsonObject(with: Data(raw.utf8)) as? [String: Any],
        let phone = setting["phone"] as? String {
        let folder = try SharedMailbox.directory(machine, phone)
        try SharedMailbox.locked(folder) {
          try SharedMailbox.remove(machine)
          for file in try SharedMailbox.fm.contentsOfDirectory(at: folder, includingPropertiesForKeys: nil)
            where file.lastPathComponent != "lock" { try SharedMailbox.fm.removeItem(at: file) }
        }
      } else { try SharedMailbox.remove(machine) }
    }
    AsyncFunction("inboxRead") { (machine: String, phone: String) -> [[String: String]] in
      let folder = try SharedMailbox.directory(machine, phone)
      return try SharedMailbox.locked(folder) {
        try SharedMailbox.fm.contentsOfDirectory(at: folder, includingPropertiesForKeys: nil)
          .filter { $0.pathExtension == "json" }.sorted { $0.lastPathComponent < $1.lastPathComponent }
          .prefix(10).map { ["name": $0.lastPathComponent, "body": String(decoding: try Data(contentsOf: $0), as: UTF8.self)] }
      }
    }
    AsyncFunction("inboxCommit") { (machine: String, phone: String, position: Int64, names: [String]) in
      let folder = try SharedMailbox.directory(machine, phone)
      try SharedMailbox.locked(folder) {
        try SharedMailbox.advance(folder, position)
        for name in names {
          guard name.range(of: "^[0-9]{16}\\.json$", options: .regularExpression) != nil else { throw SharedMailbox.failure }
          let url = folder.appendingPathComponent(name)
          if SharedMailbox.fm.fileExists(atPath: url.path) { try SharedMailbox.fm.removeItem(at: url) }
        }
      }
    }
    AsyncFunction("prepare") { (path: String) in
      // SQLite creates its journal after opening; its creation mode must also be private.
      umask(0o077)
      let fm = FileManager.default
      try fm.createDirectory(atPath: path, withIntermediateDirectories: true,
        attributes: [.posixPermissions: 0o700, .protectionKey: FileProtectionType.completeUntilFirstUserAuthentication])
      try fm.setAttributes([.posixPermissions: 0o700,
        .protectionKey: FileProtectionType.completeUntilFirstUserAuthentication], ofItemAtPath: path)
      for name in try fm.contentsOfDirectory(atPath: path) {
        try fm.setAttributes([.posixPermissions: 0o600,
          .protectionKey: FileProtectionType.completeUntilFirstUserAuthentication], ofItemAtPath: path + "/" + name)
      }
    }
  }
}
