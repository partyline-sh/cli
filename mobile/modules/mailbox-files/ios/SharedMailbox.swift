import Foundation
import Security
import Darwin

// This service contains mailbox tokens and routing metadata only. Never pairing/decryption keys.
enum SharedMailbox {
  static let failure = NSError(domain: "Mailbox unavailable", code: 1)
  static let fm = FileManager.default
  static let service = "partyline.mailbox.shared.v1"
  static var accessGroup: String { get throws {
    guard let group = Bundle.main.object(forInfoDictionaryKey: "MailboxKeychainGroup") as? String,
      !group.contains("$(") else { throw failure }
    return group
  } }
  static func query(_ machine: String? = nil) throws -> [String: Any] {
    var q: [String: Any] = [kSecClass as String: kSecClassGenericPassword,
      kSecAttrService as String: service, kSecAttrAccessGroup as String: try accessGroup]
    if let machine { q[kSecAttrAccount as String] = machine }
    return q
  }
  static func get(_ machine: String) throws -> String? {
    var q = try query(machine); q[kSecReturnData as String] = true
    var result: CFTypeRef?
    let status = SecItemCopyMatching(q as CFDictionary, &result)
    if status == errSecItemNotFound { return nil }
    guard status == errSecSuccess, let data = result as? Data,
      let raw = String(data: data, encoding: .utf8) else { throw failure }
    return raw
  }
  static func set(_ machine: String, _ raw: String) throws {
    let q = try query(machine)
    let values: [String: Any] = [kSecValueData as String: Data(raw.utf8),
      kSecAttrAccessible as String: kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly]
    var status = SecItemUpdate(q as CFDictionary, values as CFDictionary)
    if status == errSecItemNotFound { status = SecItemAdd(q.merging(values) { _, v in v } as CFDictionary, nil) }
    guard status == errSecSuccess else { throw failure }
  }
  static func accounts() throws -> [String] {
    var q = try query(); q[kSecReturnAttributes as String] = true; q[kSecMatchLimit as String] = kSecMatchLimitAll
    var result: CFTypeRef?
    let status = SecItemCopyMatching(q as CFDictionary, &result)
    if status == errSecItemNotFound { return [] }
    guard status == errSecSuccess, let rows = result as? [[String: Any]] else { throw failure }
    return rows.compactMap { $0[kSecAttrAccount as String] as? String }
  }
  static func remove(_ machine: String) throws {
    let status = SecItemDelete(try query(machine) as CFDictionary)
    guard status == errSecSuccess || status == errSecItemNotFound else { throw failure }
  }
  static func validID(_ value: String) -> Bool { value.range(of: "^[a-f0-9]{32}$", options: .regularExpression) != nil }
  static func directory(_ machine: String, _ phone: String) throws -> URL {
    guard validID(machine), validID(phone), let root = fm.containerURL(forSecurityApplicationGroupIdentifier: "group.sh.partyline.mobile.mailbox") else { throw failure }
    umask(0o077)
    let inbox = root.appendingPathComponent("inbox", isDirectory: true)
    let folder = inbox.appendingPathComponent(machine + "-" + phone, isDirectory: true)
    for url in [inbox, folder] {
      try fm.createDirectory(at: url, withIntermediateDirectories: true, attributes: [
        .posixPermissions: 0o700, .protectionKey: FileProtectionType.completeUntilFirstUserAuthentication])
      try fm.setAttributes([.posixPermissions: 0o700,
        .protectionKey: FileProtectionType.completeUntilFirstUserAuthentication], ofItemAtPath: url.path)
      var resource = url; var values = URLResourceValues(); values.isExcludedFromBackup = true
      try resource.setResourceValues(values)
    }
    return folder
  }
  // The extension holds this across fetch/save/ack. The app waits before importing or unpairing.
  static func locked<T>(_ folder: URL, _ operation: () throws -> T) throws -> T {
    let fd = open(folder.appendingPathComponent("lock").path, O_CREAT | O_RDWR, 0o600)
    guard fd >= 0 else { throw failure }; defer { close(fd) }
    try fm.setAttributes([.posixPermissions: 0o600,
      .protectionKey: FileProtectionType.completeUntilFirstUserAuthentication], ofItemAtPath: folder.appendingPathComponent("lock").path)
    guard flock(fd, LOCK_EX) == 0 else { throw failure }; defer { flock(fd, LOCK_UN) }
    for file in try fm.contentsOfDirectory(at: folder, includingPropertiesForKeys: nil) where file.pathExtension == "tmp" {
      try fm.removeItem(at: file)
    }
    return try operation()
  }
  static func write(_ data: Data, _ url: URL) throws {
    // O_EXCL temp + fsync + rename + directory fsync: no ack of a partial write.
    let temp = url.deletingLastPathComponent().appendingPathComponent(UUID().uuidString + ".tmp")
    let fd = open(temp.path, O_CREAT | O_EXCL | O_WRONLY, 0o600)
    guard fd >= 0 else { throw failure }
    defer { close(fd); try? fm.removeItem(at: temp) }
    try fm.setAttributes([.protectionKey: FileProtectionType.completeUntilFirstUserAuthentication], ofItemAtPath: temp.path)
    try data.withUnsafeBytes { bytes in
      var offset = 0
      while offset < bytes.count {
        let count = Darwin.write(fd, bytes.baseAddress!.advanced(by: offset), bytes.count - offset)
        guard count > 0 else { throw failure }; offset += count
      }
    }
    guard fsync(fd) == 0, rename(temp.path, url.path) == 0 else { throw failure }
    let dir = open(url.deletingLastPathComponent().path, O_RDONLY)
    guard dir >= 0 else { throw failure }; defer { close(dir) }
    guard fsync(dir) == 0 else { throw failure }
  }
  static func position(_ folder: URL) throws -> Int64 {
    let url = folder.appendingPathComponent("position")
    if !fm.fileExists(atPath: url.path) { return 0 }
    guard let n = Int64(String(decoding: try Data(contentsOf: url), as: UTF8.self)), n >= 0 else { throw failure }
    return n
  }
  static func advance(_ folder: URL, _ position: Int64) throws {
    guard position >= 0 else { throw failure }
    try write(Data(String(max(try self.position(folder), position)).utf8), folder.appendingPathComponent("position"))
  }
}
