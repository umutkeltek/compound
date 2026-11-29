import Darwin
import Foundation

final class ActivitySpool {
    private struct SequenceState: Codable {
        let last_seq: Int64
    }

    struct Start {
        let sequence: Int64
        let gapReason: String?
    }

    let root: URL
    private let files = FileManager.default
    private var descriptor: Int32 = -1

    init(root: URL) {
        self.root = root
    }

    deinit {
        if descriptor >= 0 { _ = close(descriptor) }
    }

    var directory: URL { root.appendingPathComponent("spool", isDirectory: true) }
    var marker: URL { root.appendingPathComponent("running.marker") }
    var state: URL { root.appendingPathComponent("state.json") }

    func begin() throws -> Start {
        try files.createDirectory(at: directory, withIntermediateDirectories: true,
                                  attributes: [.posixPermissions: 0o700])
        try acquire()
        let interrupted = files.fileExists(atPath: marker.path)
        if !interrupted && !files.createFile(atPath: marker.path, contents: nil,
                                             attributes: [.posixPermissions: 0o600]) {
            throw CocoaError(.fileWriteUnknown)
        }
        let reason = interrupted ? "unclean_shutdown" : nil
        do {
            let saved = try JSONDecoder().decode(SequenceState.self, from: Data(contentsOf: state))
            guard saved.last_seq >= 0, saved.last_seq < Int64.max else {
                throw CocoaError(.fileReadCorruptFile)
            }
            return Start(sequence: saved.last_seq, gapReason: reason)
        } catch let error as CocoaError where error.code == .fileReadNoSuchFile {
            let entries = try files.contentsOfDirectory(atPath: directory.path)
            let hasSpool = entries.contains { $0.hasSuffix(".ndjson") }
            return Start(sequence: 0, gapReason: reason ?? (hasSpool ? "seq_state_lost" : nil))
        } catch {
            return Start(sequence: 0, gapReason: reason ?? "seq_state_lost")
        }
    }

    private func acquire() throws {
        guard descriptor < 0 else { throw POSIXError(.EALREADY) }
        let path = root.appendingPathComponent("running.lock").path
        let opened = open(path, O_CREAT | O_RDWR | O_NOFOLLOW | O_CLOEXEC, mode_t(0o600))
        guard opened >= 0 else { throw POSIXError(POSIXErrorCode(rawValue: errno) ?? .EIO) }
        if flock(opened, LOCK_EX | LOCK_NB) != 0 {
            let failure = POSIXError(POSIXErrorCode(rawValue: errno) ?? .EIO)
            _ = close(opened)
            throw failure
        }
        descriptor = opened
    }

    func append(_ line: Data, day: String, sequence: Int64) throws {
        let sequenceData = try JSONEncoder().encode(SequenceState(last_seq: sequence))
        try sequenceData.write(to: state, options: .atomic)
        try files.setAttributes([.posixPermissions: 0o600], ofItemAtPath: state.path)

        let target = directory.appendingPathComponent(day + ".ndjson")
        if !files.fileExists(atPath: target.path) &&
            !files.createFile(atPath: target.path, contents: nil, attributes: [.posixPermissions: 0o600]) {
            throw CocoaError(.fileWriteUnknown)
        }
        let handle = try FileHandle(forUpdating: target)
        defer { try? handle.close() }
        let length = try handle.seekToEnd()
        if length > 0 {
            try handle.seek(toOffset: length - 1)
            if try handle.read(upToCount: 1) != Data([0x0A]) {
                try handle.seek(toOffset: length)
                try handle.write(contentsOf: Data([0x0A]))
            }
        }
        try handle.write(contentsOf: line)
        try handle.synchronize()
    }

    func finish() throws {
        try files.removeItem(at: marker)
    }
}
