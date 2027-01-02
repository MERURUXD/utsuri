import AppKit

public typealias SidebarSend = @convention(c) (Int32, UInt64) -> Void

@MainActor private var sidebarKey: UInt8 = 0

@MainActor
@_cdecl("utsuri_sidebar_lookup")
public func sidebarLookup(_ window: UnsafeMutableRawPointer) -> UnsafeMutableRawPointer? {
    let owner = Unmanaged<NSWindow>.fromOpaque(window).takeUnretainedValue()
    guard let host = objc_getAssociatedObject(owner, &sidebarKey) as? SidebarHost else { return nil }
    return Unmanaged.passUnretained(host).toOpaque()
}

@MainActor
@_cdecl("utsuri_sidebar_create")
public func sidebarCreate(_ window: UnsafeMutableRawPointer, _ send: @escaping SidebarSend) -> UnsafeMutableRawPointer {
    let owner = Unmanaged<NSWindow>.fromOpaque(window).takeUnretainedValue()
    let host = SidebarHost(send: send)
    objc_setAssociatedObject(owner, &sidebarKey, host, .OBJC_ASSOCIATION_RETAIN_NONATOMIC)
    return Unmanaged.passUnretained(host).toOpaque()
}

@MainActor
@_cdecl("utsuri_sidebar_settings")
public func sidebarSettings(_ handle: UnsafeMutableRawPointer) -> UnsafeMutableRawPointer {
    let table = Unmanaged<SidebarHost>.fromOpaque(handle).takeUnretainedValue().table
    return Unmanaged.passUnretained(table.settings).toOpaque()
}

@MainActor
@_cdecl("utsuri_sidebar_display")
public func sidebarDisplay(_ handle: UnsafeMutableRawPointer, _ selected: Int32, _ active: Int32,
                           _ words: Double, _ dark: Bool, _ rgb: UInt32) {
    let table = Unmanaged<SidebarHost>.fromOpaque(handle).takeUnretainedValue().table
    table.display(selected: Int(selected), active: Int(active), words: words, dark: dark, rgb: rgb)
}

@MainActor
@_cdecl("utsuri_sidebar_current")
public func sidebarCurrent(_ handle: UnsafeMutableRawPointer, _ generation: UInt64) -> Bool {
    Unmanaged<SidebarHost>.fromOpaque(handle).takeUnretainedValue().table.generation == generation
}

@MainActor
@_cdecl("utsuri_sidebar_detach")
public func sidebarDetach(_ handle: UnsafeMutableRawPointer) {
    Unmanaged<SidebarHost>.fromOpaque(handle).takeUnretainedValue().table.generation &+= 1
}

enum SidebarRows {
    static let settings = ("设置", "gearshape", "gearshape")

    // Source lists add vertical padding on some macOS versions. The Go
    // host already reserves the space above and below the six rows.
    static func tableFrame(in bounds: NSRect, topInset: CGFloat) -> NSRect {
        bounds.insetBy(dx: 0, dy: -topInset)
    }

    static func columns(inset: CGFloat) -> (iconCenter: CGFloat, labelStart: CGFloat) {
        (30 - inset, 50 - inset)
    }

    static let items = [
        ("首页", "house", "house.fill"),
        ("放送日历", "calendar", "calendar"),
        ("探索", "safari", "safari.fill"),
        ("追番", "books.vertical", "books.vertical.fill"),
        ("观看历史", "clock", "clock.fill"),
        ("下载", "arrow.down.circle", "arrow.down.circle.fill"),
    ]

    static func item(_ row: Int) -> Int? {
        guard (0...6).contains(row), row != 3 else { return nil }
        return row < 3 ? row : row - 1
    }

    static func row(_ item: Int) -> Int? {
        guard items.indices.contains(item) else { return nil }
        return item < 3 ? item : item + 1
    }
}

private final class SidebarHost: NSView {
    let table: Sidebar
    override var isFlipped: Bool { true }

    init(send: @escaping SidebarSend) {
        table = Sidebar(send: send)
        super.init(frame: table.frame)
        clipsToBounds = true
        addSubview(table)
        needsLayout = true
    }

    required init?(coder: NSCoder) { nil }

    override func layout() {
        super.layout()
        let inset = table.rect(ofRow: 0).minY
        let frame = SidebarRows.tableFrame(in: bounds, topInset: inset)
        if table.frame != frame { table.frame = frame }
    }
}

private final class SidebarCell: NSView {
    let icon = NSImageView()
    let label = NSTextField(labelWithString: "")
    let badge = NSTextField(labelWithString: "")
    let dot = NSView()

    private var selected: Bool?
    private var downloads = -1

    init() {
        super.init(frame: .zero)
        icon.symbolConfiguration = .init(pointSize: 17, weight: .regular)
        badge.font = .monospacedDigitSystemFont(ofSize: 12, weight: .medium)
        badge.textColor = .secondaryLabelColor
        dot.wantsLayer = true
        dot.layer?.cornerRadius = 3
        for child in [icon, label, badge, dot] {
            child.setAccessibilityElement(false)
            addSubview(child)
        }
        setAccessibilityElement(true)
        setAccessibilityRole(.staticText)
    }

    required init?(coder: NSCoder) { nil }

    override func layout() {
        super.layout()
        // Source-list insets depend on the OS. Measure from the table edge.
        let inset = enclosingTable.map { convert(bounds, to: $0).minX } ?? 0
        let (x, start) = SidebarRows.columns(inset: inset)
        let y = bounds.midY
        icon.frame = NSRect(x: x-11, y: y-11, width: 22, height: 22)
        label.frame.origin = NSPoint(x: start, y: y-label.frame.height/2)
        badge.frame.origin = NSPoint(x: bounds.maxX-badge.frame.width-8, y: y-badge.frame.height/2)
        dot.frame = NSRect(x: x+8, y: y+6, width: 6, height: 6)
    }

    weak var enclosingTable: NSTableView?

    func update(_ symbols: (String, String, String), selected: Bool, count: Int, words: CGFloat, accent: NSColor) {
        let (title, normal, filled) = symbols
        if self.selected != selected {
            self.selected = selected
            icon.image = NSImage(systemSymbolName: selected ? filled : normal, accessibilityDescription: nil)
            label.stringValue = title
            label.font = .systemFont(ofSize: 14, weight: selected ? .semibold : .regular)
            label.sizeToFit()
            needsLayout = true
        }
        icon.contentTintColor = selected ? accent : .secondaryLabelColor
        if downloads != count {
            downloads = count
            badge.stringValue = count > 0 ? String(count) : ""
            badge.sizeToFit()
            setAccessibilityLabel(count > 0 ? "\(title) · \(count) 项" : title)
            needsLayout = true
        }
        label.alphaValue = words
        badge.alphaValue = words
        dot.layer?.backgroundColor = accent.cgColor
        dot.alphaValue = count > 0 ? 1 - words : 0
        toolTip = words < 1 ? accessibilityLabel() : nil
    }
}

private final class SidebarSettings: NSButton {
    let content = SidebarCell()

    override func layout() {
        super.layout()
        content.frame = bounds
    }

    override func hitTest(_ point: NSPoint) -> NSView? {
        super.hitTest(point) == nil ? nil : self
    }

    override func highlight(_ flag: Bool) {
        super.highlight(flag)
        content.alphaValue = flag ? 0.55 : 1
    }
}

private final class Sidebar: NSTableView, NSTableViewDelegate, NSTableViewDataSource {
    var generation: UInt64 = 0
    private let send: SidebarSend
    private let cells = SidebarRows.items.map { _ in SidebarCell() }
    let settings = SidebarSettings(frame: .zero)
    private var syncing = false

    init(send: @escaping SidebarSend) {
        self.send = send
        super.init(frame: NSRect(x: 0, y: 0, width: 200, height: 260))
        style = .sourceList
        // The selected row already indicates keyboard focus.
        focusRingType = .none
        headerView = nil
        backgroundColor = .clear
        intercellSpacing = .zero
        rowHeight = 40
        allowsEmptySelection = false
        columnAutoresizingStyle = .lastColumnOnlyAutoresizingStyle
        allowsColumnResizing = false
        let column = NSTableColumn(identifier: .init("navigation"))
        column.minWidth = 0
        column.width = bounds.width
        column.resizingMask = .autoresizingMask
        addTableColumn(column)
        syncing = true
        delegate = self
        dataSource = self
        syncing = false
        settings.isBordered = false
        settings.title = ""
        settings.content.setAccessibilityElement(false)
        settings.addSubview(settings.content)
        settings.needsLayout = true
        settings.target = self
        settings.action = #selector(openSettings)
        settings.setAccessibilityLabel("设置")
    }

    required init?(coder: NSCoder) { nil }

    @objc private func openSettings() { send(-1, generation) }

    func numberOfRows(in tableView: NSTableView) -> Int { 7 }

    func tableView(_ tableView: NSTableView, heightOfRow row: Int) -> CGFloat {
        row == 3 ? 20 : 40
    }

    func tableView(_ tableView: NSTableView, shouldSelectRow row: Int) -> Bool {
        SidebarRows.item(row) != nil
    }

    func tableView(_ tableView: NSTableView, viewFor column: NSTableColumn?, row: Int) -> NSView? {
        guard let item = SidebarRows.item(row) else { return nil }
        cells[item].enclosingTable = self
        return cells[item]
    }

    func tableViewSelectionDidChange(_ notification: Notification) {
        guard !syncing, let item = SidebarRows.item(selectedRow) else { return }
        send(Int32(item), generation)
    }

    override func keyDown(with event: NSEvent) {
        if let key = event.charactersIgnoringModifiers, [" ", "\r", "\u{3}"].contains(key),
           event.modifierFlags.intersection([.command, .option, .control]).isEmpty,
           let item = SidebarRows.item(selectedRow) {
            if !event.isARepeat { send(Int32(item), generation) }
            return
        }
        super.keyDown(with: event)
    }

    override func mouseDown(with event: NSEvent) {
        let hit = row(at: convert(event.locationInWindow, from: nil))
        guard let item = SidebarRows.item(hit) else {
            window?.performDrag(with: event)
            return
        }
        // Clicking the current section also returns from a detail page.
        if hit == selectedRow { send(Int32(item), generation) }
        super.mouseDown(with: event)
    }

    func display(selected: Int, active: Int, words: CGFloat, dark: Bool, rgb: UInt32) {
        syncing = true
        defer { syncing = false }
        let theme: NSAppearance.Name = dark ? .darkAqua : .aqua
        if appearance?.name != theme {
            appearance = NSAppearance(named: theme)
            settings.appearance = appearance
        }
        if let row = SidebarRows.row(selected), selectedRow != row {
            selectRowIndexes(IndexSet(integer: row), byExtendingSelection: false)
        }
        let accent = NSColor(srgbRed: CGFloat(rgb >> 16)/255, green: CGFloat((rgb >> 8) & 255)/255,
                             blue: CGFloat(rgb & 255)/255, alpha: 1)
        for (i, cell) in cells.enumerated() {
            cell.update(SidebarRows.items[i], selected: i == selected, count: i == 5 ? active : 0, words: words, accent: accent)
        }
        settings.content.update(SidebarRows.settings, selected: false, count: 0, words: words, accent: accent)
        settings.toolTip = words < 1 ? "设置" : nil
    }
}
