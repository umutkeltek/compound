import Foundation

if CommandLine.arguments.count == 3 && CommandLine.arguments[1] == "--check-second-owner" {
    let contender = ActivitySpool(root: URL(fileURLWithPath: CommandLine.arguments[2], isDirectory: true))
    do {
        _ = try contender.begin()
        exit(1)
    } catch let error as POSIXError where error.code == .EWOULDBLOCK {
        exit(0)
    } catch {
        exit(2)
    }
}

let files = FileManager.default
let root = files.temporaryDirectory.appendingPathComponent(UUID().uuidString, isDirectory: true)
defer { try? files.removeItem(at: root) }
var current: ActivitySpool? = ActivitySpool(root: root)
let day = "2000-01-01"
let target = current!.directory.appendingPathComponent(day + ".ndjson")
let first = try current!.begin()
precondition(first.sequence == 0 && first.gapReason == nil)
precondition(files.fileExists(atPath: current!.marker.path))

let child = Process()
child.executableURL = URL(fileURLWithPath: CommandLine.arguments[0])
child.arguments = ["--check-second-owner", root.path]
try child.run()
child.waitUntilExit()
precondition(child.terminationStatus == 0, "a second process acquired the active spool")
precondition(files.fileExists(atPath: current!.marker.path))

try files.createDirectory(at: target, withIntermediateDirectories: false)
do {
    try current!.append(Data("fixture\n".utf8), day: day, sequence: 1)
    preconditionFailure("a spool write could not have succeeded")
} catch {
    precondition(files.fileExists(atPath: current!.marker.path))
}
try files.removeItem(at: target)
current = nil
current = ActivitySpool(root: root)
let restarted = try current!.begin()
precondition(restarted.sequence == 1 && restarted.gapReason == "unclean_shutdown")
try Data("partial".utf8).write(to: target)
try current!.append(Data("gap\n".utf8), day: day, sequence: 2)
let recovered = try String(contentsOf: target, encoding: .utf8)
precondition(recovered == "partial\ngap\n")
try current!.finish()
current = nil

current = ActivitySpool(root: root)
let clean = try current!.begin()
precondition(clean.sequence == 2 && clean.gapReason == nil)
try current!.finish()
try Data("unreadable state".utf8).write(to: current!.state)
current = nil

current = ActivitySpool(root: root)
let lost = try current!.begin()
precondition(lost.gapReason == "seq_state_lost")
try current!.finish()
try files.removeItem(at: current!.state)
current = nil

current = ActivitySpool(root: root)
let missing = try current!.begin()
precondition(missing.gapReason == "seq_state_lost")
