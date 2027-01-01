import AppKit

// The grid follows the order of the season strip, newest first.
@MainActor
final class YearGrid: NSViewController {
    static let columns = 4
    private(set) var buttons: [NSButton] = []
    private let years: ClosedRange<Int>
    private let selected: Int
    private let choose: (Int) -> Void

    init(years: ClosedRange<Int>, selected: Int, choose: @escaping (Int) -> Void) {
        self.years = years
        self.selected = selected
        self.choose = choose
        super.init(nibName: nil, bundle: nil)
    }

    required init?(coder: NSCoder) { fatalError() }

    override func loadView() {
        let rows = (years.count + Self.columns - 1) / Self.columns
        let pitch = NSSize(width: 60, height: 30)
        let padding: CGFloat = 10
        view = NSView(frame: NSRect(x: 0, y: 0, width: pitch.width * CGFloat(Self.columns) + padding * 2,
                                    height: pitch.height * CGFloat(rows) + padding * 2))
        view.setAccessibilityLabel("年份")
        for (i, year) in years.reversed().enumerated() {
            let button = NSButton(title: String(year), target: self, action: #selector(chosen))
            button.setButtonType(.pushOnPushOff)
            button.tag = year
            button.bezelStyle = .push
            button.state = year == selected ? .on : .off
            button.showsBorderOnlyWhileMouseInside = year != selected
            if year == selected { button.bezelColor = .controlAccentColor }
            button.font = .monospacedDigitSystemFont(ofSize: 13, weight: year == selected ? .semibold : .regular)
            button.setAccessibilityLabel("\(year) 年")
            button.frame = NSRect(x: padding + CGFloat(i % Self.columns) * pitch.width,
                                  y: padding + CGFloat(rows - 1 - i / Self.columns) * pitch.height,
                                  width: pitch.width, height: pitch.height)
            view.addSubview(button)
            buttons.last?.nextKeyView = button
            buttons.append(button)
        }
        buttons.last?.nextKeyView = buttons.first
        preferredContentSize = view.frame.size
    }

    var initialButton: NSButton? { buttons.first { $0.tag == selected } ?? buttons.first }

    override func viewDidAppear() {
        super.viewDidAppear()
        view.window?.makeFirstResponder(initialButton)
    }

    @objc private func chosen(_ sender: NSButton) { choose(sender.tag) }

    override func cancelOperation(_ sender: Any?) { choose(0) }

    override func keyDown(with event: NSEvent) {
        guard let button = view.window?.firstResponder as? NSButton,
              let i = buttons.firstIndex(of: button) else { return super.keyDown(with: event) }
        let next: Int
        switch event.keyCode {
        case 123: next = i - 1
        case 124: next = i + 1
        case 125: next = i + Self.columns
        case 126: next = i - Self.columns
        case 115: next = 0
        case 119: next = buttons.count - 1
        case 36, 76: choose(button.tag); return
        case 53: choose(0); return
        default: return super.keyDown(with: event)
        }
        if buttons.indices.contains(next) { view.window?.makeFirstResponder(buttons[next]) }
    }
}

@MainActor
final class YearPicker: NSObject, NSPopoverDelegate {
    weak var parent: NSView?
    private(set) var popover: NSPopover?
    private let done: (Int32) -> Void

    init(parent: NSView, done: @escaping (Int32) -> Void) {
        self.parent = parent
        self.done = done
        super.init()
        NotificationCenter.default.addObserver(self, selector: #selector(resized),
            name: NSWindow.didResizeNotification, object: parent.window)
    }

    func show(box: NSRect, years: ClosedRange<Int>, selected: Int) -> Bool {
        guard let parent, parent.window != nil, popover == nil else { return false }
        let grid = YearGrid(years: years, selected: selected) { [weak self] year in
            self?.finish(year)
        }
        let panel = NSPopover()
        panel.behavior = .transient
        panel.animates = !NSWorkspace.shared.accessibilityDisplayShouldReduceMotion
        panel.contentViewController = grid
        panel.delegate = self
        popover = panel
        var rect = box
        if !parent.isFlipped { rect.origin.y = parent.bounds.height - rect.maxY }
        panel.show(relativeTo: rect, of: parent, preferredEdge: parent.isFlipped ? .maxY : .minY)
        if !panel.isShown { close(); return false }
        return true
    }

    func close() {
        let panel = popover
        popover = nil
        panel?.delegate = nil
        panel?.close()
    }

    @objc private func resized() { finish(0) }

    private func finish(_ year: Int) {
        guard popover != nil else { return }
        close()
        done(Int32(year))
    }

    func popoverDidClose(_ notification: Notification) {
        guard let panel = notification.object as? NSPopover, panel === popover else { return }
        popover = nil
        done(0)
    }
}

public typealias YearChoice = @convention(c) (Int32) -> Void

@MainActor
@_cdecl("utsuri_year_create")
public func createYears(_ raw: UnsafeMutableRawPointer, _ done: @escaping YearChoice) -> UnsafeMutableRawPointer? {
    let window = Unmanaged<NSWindow>.fromOpaque(raw).takeUnretainedValue()
    guard let parent = window.contentView else { return nil }
    return Unmanaged.passRetained(YearPicker(parent: parent, done: done)).toOpaque()
}

@MainActor
@_cdecl("utsuri_year_show")
public func showYears(_ handle: UnsafeMutableRawPointer, _ x: Int32, _ y: Int32, _ w: Int32, _ h: Int32,
                      _ first: Int32, _ last: Int32, _ selected: Int32) -> Bool {
    guard first <= last, w > 0, h > 0 else { return false }
    let picker = Unmanaged<YearPicker>.fromOpaque(handle).takeUnretainedValue()
    let box = NSRect(x: Int(x), y: Int(y), width: Int(w), height: Int(h))
    return picker.show(box: box, years: Int(first)...Int(last), selected: Int(selected))
}

@MainActor
@_cdecl("utsuri_year_close")
public func closeYears(_ handle: UnsafeMutableRawPointer) {
    Unmanaged<YearPicker>.fromOpaque(handle).takeUnretainedValue().close()
}

@MainActor
@_cdecl("utsuri_year_release")
public func releaseYears(_ handle: UnsafeMutableRawPointer) {
    Unmanaged<YearPicker>.fromOpaque(handle).takeRetainedValue().close()
}
