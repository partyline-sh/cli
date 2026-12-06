import Foundation

struct MailboxBatch: Codable {
  struct Envelope: Codable { let seq: Int64; let data: String }
  struct Tombstone: Codable { let from: Int64; let to: Int64 }
  let envelopes: [Envelope]
  let tombstones: [Tombstone]
  let ack: Int64
  let high: Int64

  // Pure validation: only contiguous, bounded ciphertext/tombstones prove receipt.
  func position(after: Int64) throws -> Int64 {
    let limit: Int64 = 9_007_199_254_740_991
    guard ack >= 0, ack <= after, high >= ack, high <= limit, envelopes.count <= 10 else { throw SharedMailbox.failure }
    var ranges: [(Int64, Int64)] = []
    for e in envelopes {
      guard e.seq > 0, e.seq <= high, e.data.count <= 43692,
        let bytes = Data(base64Encoded: e.data), (48...32768).contains(bytes.count),
        bytes.base64EncodedString() == e.data else { throw SharedMailbox.failure }
      ranges.append((e.seq, e.seq))
    }
    for t in tombstones {
      guard t.from > 0, t.to >= t.from, t.to <= high else { throw SharedMailbox.failure }
      ranges.append((t.from, t.to))
    }
    var position = after
    for (from, to) in ranges.sorted(by: { $0.0 < $1.0 }) {
      if to <= position { continue }
      guard from == position + 1 else { throw SharedMailbox.failure }
      position = to
    }
    guard position >= high || position > after else { throw SharedMailbox.failure }
    return position
  }
}
