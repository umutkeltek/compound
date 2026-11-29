// compound-activity-sensor — Tier-0 ambient-activity collector (slice 1).
//
// Emits a content-free NDJSON stream (compound.activity_observation.v0.2) of app focus, idle, and
// lock transitions to a local spool dir. The compound membrane (`compound activity drain`) is the
// sole consumer; this process holds ZERO authority: no titles, no URLs, no network, no
// COMPOUND_HOME access, and only zero-permission APIs (no Accessibility/TCC prompts):
//   - NSWorkspace.didActivateApplicationNotification  (app focus)
//   - CGEventSource.secondsSinceLastEventType          (idle, polled on a 30 s timer)
//   - DistributedNotificationCenter screenIsLocked/Unlocked (lock)
//
// Coverage honesty: a monotonic seq persists to a state file and a running marker detects unclean
// shutdown — the next start emits capture_gap so a silent outage never reads as inactivity.

import AppKit
import CoreGraphics
import Foundation

let schemaVersion = "compound.activity_observation.v0.2"
let engineID = "macos-activity-sensor"
let engineRevision = "0.2.0"
let idlePollSeconds: TimeInterval = 30
let idleThresholdSeconds: Double = 120

struct Engine: Codable {
    let id: String
    let revision: String
}

// The closed Tier-0 event shape. There is no title/url/document field BY SCHEMA; the membrane's
// strict decoder refuses any unknown key, so this struct must stay in lockstep with the Go side.
struct ActivityEvent: Codable {
    let schema_version: String
    let seq: Int64
    let ts: String
    let kind: String
    let bundle_id: String
    let app_name: String
    let engine: Engine
    var meta: [String: String]?
}

let fm = FileManager.default
let baseDir = fm.homeDirectoryForCurrentUser
    .appendingPathComponent("Library/Application Support/compound-activity", isDirectory: true)
let spool = ActivitySpool(root: baseDir)

func stopWithStorageError(_ error: Error) -> Never {
    FileHandle.standardError.write(Data(("Activity sensor storage failed: " + error.localizedDescription + "\n").utf8))
    exit(1)
}

let isoFormatter: ISO8601DateFormatter = {
    let f = ISO8601DateFormatter()
    f.formatOptions = [.withInternetDateTime]
    f.timeZone = TimeZone(identifier: "UTC")
    return f
}()

let dayFormatter: DateFormatter = {
    let f = DateFormatter()
    f.dateFormat = "yyyy-MM-dd"
    f.timeZone = TimeZone(identifier: "UTC")
    f.locale = Locale(identifier: "en_US_POSIX")
    return f
}()

// Emitter serializes every write: seq is monotonic across restarts (persisted per event), spool
// files rotate by UTC day, and file modes stay 0600 (operator-private evidence).
final class Emitter {
    private let queue = DispatchQueue(label: "compound.activity.emitter")
    private var seq: Int64
    private let encoder: JSONEncoder

    init(sequence: Int64) {
        encoder = JSONEncoder()
        encoder.outputFormatting = [.sortedKeys, .withoutEscapingSlashes]
        seq = sequence
    }

    func emit(kind: String, bundleID: String = "", appName: String = "", meta: [String: String]? = nil) {
        queue.sync {
            do {
                guard seq < Int64.max else { throw CocoaError(.fileWriteUnknown) }
                seq += 1
                let now = Date()
                let event = ActivityEvent(
                    schema_version: schemaVersion, seq: seq, ts: isoFormatter.string(from: now),
                    kind: kind, bundle_id: bundleID, app_name: appName,
                    engine: Engine(id: engineID, revision: engineRevision), meta: meta)
                var line = try encoder.encode(event)
                line.append(0x0A)
                try spool.append(line, day: dayFormatter.string(from: now), sequence: seq)
            } catch {
                stopWithStorageError(error)
            }
        }
    }
}

let startup: ActivitySpool.Start
do {
    startup = try spool.begin()
} catch {
    stopWithStorageError(error)
}
let emitter = Emitter(sequence: startup.sequence)
if let reason = startup.gapReason {
    emitter.emit(kind: "capture_gap", meta: ["reason": reason])
}

// Anchor the session: a run starting mid-focus still knows the current foreground app.
if let front = NSWorkspace.shared.frontmostApplication {
    emitter.emit(kind: "app_activated",
        bundleID: front.bundleIdentifier ?? "unknown", appName: front.localizedName ?? "")
}

// --- app focus ---

NSWorkspace.shared.notificationCenter.addObserver(
    forName: NSWorkspace.didActivateApplicationNotification, object: nil, queue: .main
) { note in
    guard let app = note.userInfo?[NSWorkspace.applicationUserInfoKey] as? NSRunningApplication else {
        return
    }
    emitter.emit(kind: "app_activated",
        bundleID: app.bundleIdentifier ?? "unknown", appName: app.localizedName ?? "")
}

// --- lock / unlock ---

let distributed = DistributedNotificationCenter.default()
distributed.addObserver(
    forName: NSNotification.Name("com.apple.screenIsLocked"), object: nil, queue: .main
) { _ in emitter.emit(kind: "screen_locked") }
distributed.addObserver(
    forName: NSNotification.Name("com.apple.screenIsUnlocked"), object: nil, queue: .main
) { _ in emitter.emit(kind: "screen_unlocked") }

// --- idle (polled; min over concrete input types avoids the any-event constant, still zero-TCC) ---

let idleProbeTypes: [CGEventType] = [
    .keyDown, .mouseMoved, .leftMouseDown, .rightMouseDown, .otherMouseDown, .scrollWheel,
]

func secondsSinceLastInput() -> Double {
    idleProbeTypes.map {
        CGEventSource.secondsSinceLastEventType(.combinedSessionState, eventType: $0)
    }.min() ?? 0
}

var idle = false
let idleTimer = Timer(timeInterval: idlePollSeconds, repeats: true) { _ in
    let seconds = secondsSinceLastInput()
    if !idle && seconds >= idleThresholdSeconds {
        idle = true
        emitter.emit(kind: "idle_started", meta: ["idle_seconds": String(Int(seconds))])
    } else if idle && seconds < idleThresholdSeconds {
        idle = false
        emitter.emit(kind: "idle_ended")
    }
}
RunLoop.main.add(idleTimer, forMode: .common)

// --- clean shutdown (marker removed => no capture_gap on next start) ---

func handleShutdown(_ signalValue: Int32) -> DispatchSourceSignal {
    signal(signalValue, SIG_IGN)
    let source = DispatchSource.makeSignalSource(signal: signalValue, queue: .main)
    source.setEventHandler {
        do {
            try spool.finish()
            exit(0)
        } catch {
            stopWithStorageError(error)
        }
    }
    source.resume()
    return source
}

let termSource = handleShutdown(SIGTERM)
let intSource = handleShutdown(SIGINT)

RunLoop.main.run()
