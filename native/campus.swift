#!/usr/bin/swift

import AppKit
import ApplicationServices

let appName = "数智东南"
let bundleID = "com.tencent.comseucampus"
let appURL = URL(fileURLWithPath: "/Applications/数智东南.app")
let navigation: Set<String> = ["消息", "日程", "工作台", "资讯", "通讯录"]
let workbenchSections: Set<String> = [
    "日常必备", "出入校园", "充值缴费", "学业生活", "教学科研",
    "信息资源", "党团组织", "后勤医疗", "迎新招生", "我的奖勤助贷", "其他",
]

struct WorkbenchApp: Encodable {
    let name: String
    var subtitle: String?
}

struct Report: Encodable {
    let app = appName
    let bundleId: String
    var version: String?
    var build: String?
    var running = false
    var accessibilityTrusted = false
    var session = "unknown"
    var categories: [String]?
    var apps: [WorkbenchApp]?
    var error: String?
    var state: String?
    var view: String?
    var conversations: [MessageRow]?
    var notices: [String]?
    var month: String?
    var events: [ScheduleRow]?
}

struct MessageRow: Encodable { let title: String; let preview: String; let time: String }
struct ScheduleRow: Encodable { let title: String; let date: String; let time: String; let location: String }

func finish(_ report: Report) -> Never {
    let encoder = JSONEncoder()
    encoder.keyEncodingStrategy = .convertToSnakeCase
    encoder.outputFormatting = [.sortedKeys, .withoutEscapingSlashes]
    do {
        print(String(decoding: try encoder.encode(report), as: UTF8.self))
        exit(report.error == nil ? 0 : 1)
    } catch {
        FileHandle.standardError.write(Data("无法编码数智东南的状态。\n".utf8))
        exit(1)
    }
}

func attribute<T>(_ name: String, of element: AXUIElement) -> T? {
    var value: CFTypeRef?
    guard AXUIElementCopyAttributeValue(element, name as CFString, &value) == .success else {
        return nil
    }
    return value as? T
}

// Unsupported attributes have AX error values in their slots. Other slots
// remain usable, just as for independent single-attribute reads.
func stringAttributes(_ names: [String], of element: AXUIElement) -> [String?] {
    var values: CFArray?
    if AXUIElementCopyMultipleAttributeValues(element, names as CFArray, [], &values) == .success,
       let items = values as? [Any], items.count == names.count {
        return items.map { $0 as? String }
    }
    return names.map { attribute($0, of: element) }
}

func workbenchApps(_ controls: ArraySlice<AXUIElement>) -> [WorkbenchApp]? {
    let deadline = ProcessInfo.processInfo.systemUptime + 4
    var apps: [WorkbenchApp] = []
    var afterSearch = false
    var newTile = false
    for control in controls {
        guard ProcessInfo.processInfo.systemUptime < deadline else { return nil }
        let fields = stringAttributes([kAXRoleAttribute, kAXTitleAttribute, kAXValueAttribute], of: control)
        guard let role = fields[0] else { return nil }
        if !afterSearch {
            if role == kAXTextFieldRole, fields[1] == "搜索" {
                let query = fields[2] ?? ""
                guard query.isEmpty else { return nil }
                afterSearch = true
            }
            continue
        }
        if role == kAXImageRole {
            newTile = true
        } else if role == kAXStaticTextRole,
                  let value = fields[2], !value.isEmpty {
            if newTile {
                apps.append(WorkbenchApp(name: value))
                newTile = false
            } else if let last = apps.indices.last, apps[last].name != value, apps[last].subtitle == nil {
                apps[last].subtitle = value
            }
        }
    }
    // The favorites section precedes the workbench grid.
    if let favoritesEnd = apps.firstIndex(where: { $0.name == "添加常用" }) {
        apps.removeFirst(favoritesEnd + 1)
    }
    var names: Set<String> = []
    let unique = apps.filter { names.insert($0.name).inserted }
    return unique.isEmpty ? nil : unique
}

func flatten(_ element: AXUIElement, depth: Int = 0) -> [AXUIElement] {
    guard depth < 8 else { return [] }
    let children: [AXUIElement] = attribute(kAXChildrenAttribute, of: element) ?? []
    return children.flatMap { [$0] + flatten($0, depth: depth + 1) }
}

func label(_ element: AXUIElement) -> String? {
    let fields = stringAttributes([kAXValueAttribute, kAXTitleAttribute, kAXDescriptionAttribute], of: element)
    return fields[0] ?? fields[1] ?? fields[2]
}

func observe(_ windows: [AXUIElement], includeWorkbench: Bool, includeApps: Bool)
    -> (signedIn: Bool, categories: [String]?, apps: [WorkbenchApp]?) {
    let mainWindows = windows.filter { (attribute(kAXTitleAttribute, of: $0) as String?) == appName }
    guard mainWindows.count == 1 else { return (false, nil, nil) }

    let controls: [AXUIElement] = attribute(kAXChildrenAttribute, of: mainWindows[0]) ?? []
    var tabs: Set<String> = []
    var categories: [String] = []
    let deadline = ProcessInfo.processInfo.systemUptime + 2
    // Service tabs can push the workbench categories past the first page of controls.
    for (index, control) in controls.enumerated() {
        if ProcessInfo.processInfo.systemUptime > deadline { break }
        guard let label = label(control) else {
            if !categories.isEmpty { break }
            continue
        }
        if navigation.contains(label) { tabs.insert(label) }
        if tabs != navigation { continue }
        if !includeWorkbench { return (true, nil, nil) }

        if categories.isEmpty {
            if label == "全部应用" { categories.append(label) }
        } else {
            guard workbenchSections.contains(label) else { break }
            categories.append(label)
        }
        if categories.count == workbenchSections.count + 1, Set(categories.dropFirst()) == workbenchSections {
            let apps = includeApps ? workbenchApps(controls.dropFirst(index + 1)) : nil
            return (true, categories, apps)
        }
    }
    return (tabs == navigation, nil, nil)
}

let usage = """
用法
  seu-campus status     检查客户端进程和可观察到的登录状态
  seu-campus workbench  读取客户端当前「工作台」的应用分类
  seu-campus catalog    读取客户端当前「工作台」的应用入口
  seu-campus messages   只读读取「消息」会话与消息中心标题
  seu-campus schedule   只读读取「日程」年月与事件

输出为 JSON。session 为 signed_in 时表示已观察到客户端登录后的导航。
"""
let arguments = Array(CommandLine.arguments.dropFirst())
if arguments == ["--help"] || arguments == ["-h"] {
    print(usage)
    exit(0)
}
guard arguments.count == 1, ["status", "workbench", "catalog", "messages", "schedule"].contains(arguments[0]) else {
    FileHandle.standardError.write(Data((usage + "\n").utf8))
    exit(2)
}

let action = arguments[0]
let readWorkbench = action == "workbench" || action == "catalog"
let readCatalog = arguments == ["catalog"]
var report = Report(bundleId: bundleID)
guard let bundle = Bundle(url: appURL), bundle.bundleIdentifier == bundleID else {
    report.session = "not_installed"
    if action == "messages" || action == "schedule" {
        report.state = "client_not_installed"
        report.error = "没有找到 /Applications/数智东南.app。"
    }
    finish(report)
}
report.version = bundle.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String
report.build = bundle.object(forInfoDictionaryKey: kCFBundleVersionKey as String) as? String
report.accessibilityTrusted = AXIsProcessTrusted()

let instances = NSRunningApplication.runningApplications(withBundleIdentifier: bundleID)
    .filter { $0.bundleURL?.standardizedFileURL.path == appURL.standardizedFileURL.path }
report.running = !instances.isEmpty
guard let instance = instances.first, instances.count == 1 else {
    if !report.running { report.session = "not_running" }
    if action == "messages" || action == "schedule" {
        report.state = "client_not_running"
        report.error = "数智东南客户端未运行。"
    } else if readWorkbench {
        report.error = "工作台需要当前 macOS 会话中有一个数智东南客户端实例。"
    }
    finish(report)
}
guard report.accessibilityTrusted else {
    if action == "messages" || action == "schedule" {
        report.state = "accessibility_denied"
        report.error = "当前调用进程没有 macOS 辅助功能读取权限。"
    } else if readWorkbench {
        report.error = "当前调用进程没有 macOS 辅助功能读取权限。"
    }
    finish(report)
}

let application = AXUIElementCreateApplication(instance.processIdentifier)
AXUIElementSetMessagingTimeout(application, 0.4)
let windows: [AXUIElement] = attribute(kAXWindowsAttribute, of: application) ?? []
let observation = observe(windows, includeWorkbench: readWorkbench, includeApps: readCatalog)
if observation.signedIn { report.session = "signed_in" }
report.categories = observation.categories
report.apps = observation.apps
if action == "messages" || action == "schedule" {
    guard let window = windows.first else { report.state = action == "messages" ? "switch_to_messages_tab" : "switch_to_schedule_tab"; finish(report) }
    let controls = flatten(window)
    let labels = controls.compactMap(label).filter { !$0.isEmpty }
    let target = action == "messages" ? "消息" : "日程"
    let selected = controls.contains { control in
        guard label(control) == target else { return false }
        let isSelected: Bool? = attribute(kAXSelectedAttribute, of: control)
        let value: String? = attribute(kAXValueAttribute, of: control)
        return isSelected == true || value == "1"
    }
    let hasViewContent = action == "messages"
        ? (labels.contains("消息中心") || controls.contains { (attribute(kAXRoleAttribute, of: $0) as String?) == kAXRowRole })
        : labels.contains { $0.range(of: #"\d{4}年\d{1,2}月"#, options: .regularExpression) != nil }
    guard selected || hasViewContent else {
        report.state = action == "messages" ? "switch_to_messages_tab" : "switch_to_schedule_tab"
        report.error = "请先在数智东南中打开「\(target)」视图。"
        finish(report)
    }
    report.state = "ok"
    report.view = target
    if action == "messages" {
        var conversations: [MessageRow] = []
        for row in controls where (attribute(kAXRoleAttribute, of: row) as String?) == kAXRowRole {
            let parts = flatten(row).compactMap(label).filter { !$0.isEmpty }
            if let title = parts.first {
                conversations.append(MessageRow(title: title, preview: parts.dropFirst().first ?? "", time: parts.dropFirst(2).first ?? ""))
            }
        }
        report.conversations = conversations
        report.notices = conversations.filter { $0.title == "消息中心" && !$0.preview.isEmpty }.map(\.preview)
        report.notices?.append(contentsOf: labels.filter { $0.contains("通知") || $0.contains("提醒") })
    } else {
        report.month = labels.first(where: { $0.range(of: #"\d{4}年\d{1,2}月"#, options: .regularExpression) != nil })
        report.events = controls.filter { (attribute(kAXRoleAttribute, of: $0) as String?) == kAXRowRole }.compactMap { row in
            let parts = flatten(row).compactMap(label).filter { !$0.isEmpty }
            guard let title = parts.first else { return nil }
            return ScheduleRow(title: title, date: parts.dropFirst().first ?? "", time: parts.dropFirst(2).first ?? "", location: parts.dropFirst(3).first ?? "")
        }
    }
    finish(report)
}
if readWorkbench, observation.categories == nil {
    report.error = "没有观测到已登录的工作台分类，请检查数智东南当前窗口。"
} else if readCatalog, observation.apps == nil {
    report.error = "没有观测到工作台应用列表，请打开「工作台」并清空搜索框。"
}
finish(report)
