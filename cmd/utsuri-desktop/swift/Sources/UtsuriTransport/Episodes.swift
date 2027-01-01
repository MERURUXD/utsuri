import AppKit

struct EpisodeList: Decodable, Equatable {
    struct Version: Decodable, Equatable {
        let id: Int64
        let title, detail: String
        let current, available: Bool
    }

    struct Row: Decodable, Equatable {
        let id: Int64
        let name, title: String
        let current, watched: Bool
        let unavailable: String

        var label: String {
            [name, title, current ? "正在播放" : "", watched ? "看过" : "", unavailable]
                .filter { !$0.isEmpty }.joined(separator: "，")
        }
    }

    let message: String
    let versions: [Version]
    let rows: [Row]

    var initialRow: Int? {
        rows.firstIndex { $0.current && $0.unavailable.isEmpty } ?? rows.firstIndex { $0.unavailable.isEmpty }
    }

    func destination(_ key: UInt16, from row: Int, page: Int) -> Int? {
        guard !rows.isEmpty else { return nil }
        let last = rows.count - 1
        let start, step: Int
        switch key {
        case 126: (start, step) = (row - 1, -1)
        case 125: (start, step) = (row + 1, 1)
        case 115: (start, step) = (0, 1)
        case 119: (start, step) = (last, -1)
        case 116: (start, step) = (max(0, row - page), -1)
        case 121: (start, step) = (min(last, row + page), 1)
        default: return nil
        }
        var index = start
        while rows.indices.contains(index) {
            if rows[index].unavailable.isEmpty { return index }
            index += step
        }
        // Page Up/Down may land inside a run of unavailable episodes.
        if key == 116 || key == 121 {
            return destination(step < 0 ? 115 : 119, from: row, page: page)
        }
        return nil
    }
}

final class EpisodePanel: PlaybackPanel, NSTableViewDataSource, NSTableViewDelegate {
    private let heading = NSTextField(labelWithString: "选集")
    let versions = NSPopUpButton(frame: .zero, pullsDown: false)
    let table = NSTableView()
    private let scroll = NSScrollView()
    private var list: EpisodeList?

    override var controls: [NSControl] { [versions, table] }
    override var entry: NSControl? { table.isEnabled ? table : nil }

    override func loadView() {
        view = NSView()
        heading.font = .systemFont(ofSize: 14, weight: .semibold)
        view.addSubview(heading)
        versions.setAccessibilityLabel("当前集版本")
        versions.controlSize = .small
        versions.lineBreakMode = .byTruncatingMiddle
        versions.target = self
        versions.action = #selector(changeVersion)
        versions.menu?.autoenablesItems = false
        view.addSubview(versions)

        scroll.drawsBackground = false
        scroll.hasVerticalScroller = true
        scroll.autohidesScrollers = true
        scroll.automaticallyAdjustsContentInsets = false
        view.addSubview(scroll)
        table.headerView = nil
        table.backgroundColor = .clear
        table.style = .inset
        table.rowHeight = 32
        table.intercellSpacing = NSSize(width: 0, height: 2)
        table.autoresizingMask = .width
        table.allowsMultipleSelection = false
        table.columnAutoresizingStyle = .uniformColumnAutoresizingStyle
        table.setAccessibilityLabel("剧集")
        let column = NSTableColumn(identifier: .init("episode"))
        column.resizingMask = .autoresizingMask
        table.addTableColumn(column)
        table.dataSource = self
        table.delegate = self
        table.target = self
        table.action = #selector(choose)
        scroll.documentView = table
    }

    override func update(_ value: PopoverState) {
        guard let next = value.episodes, list != next else { return }
        _ = view
        let old = list
        let selected = old.flatMap { $0.rows.indices.contains(table.selectedRow) ? $0.rows[table.selectedRow].id : nil }
        list = next
        heading.stringValue = next.message.isEmpty ? "选集" : next.message
        versions.isHidden = next.versions.isEmpty
        if next.versions != old?.versions {
            versions.removeAllItems()
            for v in next.versions {
                // NSMenu allows identical group names for different encodes.
                let label = [v.title, v.detail].filter { !$0.isEmpty }.joined(separator: " · ")
                let item = NSMenuItem(title: label, action: nil, keyEquivalent: "")
                item.representedObject = NSNumber(value: v.id)
                item.isEnabled = v.available
                item.toolTip = label
                versions.menu?.addItem(item)
            }
            if let index = next.versions.firstIndex(where: \.current) {
                versions.selectItem(at: index)
                versions.toolTip = versions.selectedItem?.title
            }
        }

        let width: CGFloat = 388
        if next.rows != old?.rows { table.reloadData() }
        // The inset table style places the first row below the origin.
        // Measure the last visible row, including AppKit's leading inset.
        let count = min(10, next.rows.count)
        let height = count > 0 ? ceil(table.rect(ofRow: count - 1).maxY) : 0
        resize(width: width, height: height + 56)
        heading.frame = NSRect(x: 16, y: height + 19, width: versions.isHidden ? width - 32 : 56, height: 22)
        versions.frame = NSRect(x: 78, y: height + 18, width: width - 94, height: 25)
        scroll.frame = NSRect(x: 4, y: 8, width: width - 8, height: height)
        scroll.isHidden = next.rows.isEmpty
        table.isEnabled = next.initialRow != nil
        if next.rows != old?.rows {
            table.frame.size.width = scroll.contentSize.width
            table.sizeLastColumnToFit()
            let previous = next.rows.firstIndex { $0.id == selected && $0.unavailable.isEmpty }
            if let row = previous ?? next.initialRow {
                select(row)
                if previous == nil { centerSelection() }
            }
            if old?.rows.isEmpty == true && table.isEnabled {
                view.window?.makeFirstResponder(table)
            }
        }
    }

    override func viewDidAppear() {
        super.viewDidAppear()
        centerSelection()
    }

    private func centerSelection() {
        guard table.selectedRow >= 0 else { return }
        let y = table.rect(ofRow: table.selectedRow).midY - scroll.contentSize.height / 2
        table.scroll(NSPoint(x: 0, y: max(0, min(y, table.bounds.height - scroll.contentSize.height))))
    }

    func numberOfRows(in tableView: NSTableView) -> Int { list?.rows.count ?? 0 }

    func tableView(_ tableView: NSTableView, shouldSelectRow row: Int) -> Bool {
        guard let rows = list?.rows, rows.indices.contains(row) else { return false }
        return rows[row].unavailable.isEmpty
    }

    func tableView(_ tableView: NSTableView, viewFor tableColumn: NSTableColumn?, row: Int) -> NSView? {
        guard let rows = list?.rows, rows.indices.contains(row) else { return nil }
        let cell = tableView.makeView(withIdentifier: EpisodeCell.key, owner: self) as? EpisodeCell ?? EpisodeCell()
        cell.display(rows[row], in: self)
        return cell
    }

    // VoiceOver can press a cell independently of the keyboard selection.
    // Resolve the file again in case the list changed under the cursor.
    fileprivate func pressEpisode(_ id: Int64) -> Bool {
        guard let row = list?.rows.first(where: { $0.id == id }), row.unavailable.isEmpty else { return false }
        emit(.episode, id)
        return true
    }

    private func select(_ row: Int) {
        table.selectRowIndexes(IndexSet(integer: row), byExtendingSelection: false)
        table.scrollRowToVisible(row)
    }

    @objc private func changeVersion() {
        guard let item = versions.selectedItem, item.isEnabled, let id = item.representedObject as? NSNumber else { return }
        emit(.version, id.int64Value)
    }

    @objc private func choose() {
        let clicked = table.clickedRow
        if clicked >= 0 && clicked != table.selectedRow { return }
        activateSelection()
    }

    private func activateSelection() {
        let index = table.selectedRow
        guard let rows = list?.rows, rows.indices.contains(index), rows[index].unavailable.isEmpty else { return }
        if !table.visibleRect.intersects(table.rect(ofRow: index)) {
            table.scrollRowToVisible(index)
            return
        }
        emit(.episode, rows[index].id)
    }

    override func keyDown(_ key: UInt16, on control: NSControl) -> Bool {
        guard control === table, let list else { return super.keyDown(key, on: control) }
        switch key {
        case 36, 49, 76: activateSelection()
        case 115, 116, 119, 121, 125, 126:
            let page = max(1, Int(scroll.contentSize.height / (table.rowHeight + table.intercellSpacing.height)) - 1)
            if let next = list.destination(key, from: table.selectedRow, page: page) { select(next) }
        case 123, 124: break
        default: return false
        }
        return true
    }
}

private final class EpisodeCell: NSTableCellView {
    static let key = NSUserInterfaceItemIdentifier("episode-cell")
    private let playing = NSImageView()
    private let name = NSTextField(labelWithString: "")
    private let title = NSTextField(labelWithString: "")
    private let watched = NSImageView()
    private let status = NSTextField(labelWithString: "")
    private weak var panel: EpisodePanel?
    private var episodeID: Int64 = 0

    init() {
        super.init(frame: .zero)
        identifier = Self.key
        name.font = .monospacedDigitSystemFont(ofSize: 13, weight: .medium)
        name.lineBreakMode = .byTruncatingMiddle
        title.lineBreakMode = .byTruncatingTail
        title.setContentHuggingPriority(.defaultLow, for: .horizontal)
        title.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)
        status.font = .systemFont(ofSize: 12)
        status.textColor = .secondaryLabelColor
        let stack = NSStackView(views: [playing, name, title, status, watched])
        stack.orientation = .horizontal
        stack.alignment = .centerY
        stack.spacing = 8
        stack.translatesAutoresizingMaskIntoConstraints = false
        addSubview(stack)
        NSLayoutConstraint.activate([
            stack.leadingAnchor.constraint(equalTo: leadingAnchor, constant: 4),
            stack.trailingAnchor.constraint(equalTo: trailingAnchor, constant: -4),
            stack.centerYAnchor.constraint(equalTo: centerYAnchor),
            playing.widthAnchor.constraint(equalToConstant: 14),
            name.widthAnchor.constraint(lessThanOrEqualToConstant: 136),
            watched.widthAnchor.constraint(equalToConstant: 16),
        ])
        setAccessibilityElement(true)
        setAccessibilityRole(.cell)
    }

    required init?(coder: NSCoder) { nil }

    override func accessibilityPerformPress() -> Bool {
        panel?.pressEpisode(episodeID) ?? false
    }

    func display(_ row: EpisodeList.Row, in panel: EpisodePanel) {
        self.panel = panel
        episodeID = row.id
        name.stringValue = row.name
        title.stringValue = row.title
        playing.image = row.current ? NSImage(systemSymbolName: "play.fill", accessibilityDescription: "正在播放") : nil
        watched.image = row.watched ? NSImage(systemSymbolName: "checkmark", accessibilityDescription: "看过") : nil
        status.stringValue = row.unavailable
        status.isHidden = row.unavailable.isEmpty
        title.textColor = row.unavailable.isEmpty ? .labelColor : .disabledControlTextColor
        name.textColor = title.textColor
        toolTip = row.label
        setAccessibilityLabel(row.label)
        setAccessibilityEnabled(row.unavailable.isEmpty)
    }
}
