import AppKit

public typealias SearchChanged = @convention(c) (UInt64) -> Void

// A toolbar replacement can mount before the previous cleanup runs.
// An edit can likewise be superseded while waiting in the Go UI queue.
struct SearchSession {
    private(set) var mount: UInt64 = 0
    private(set) var revision: UInt64 = 0
    private(set) var committed: NSString = ""

    mutating func attach() -> UInt64 {
        mount &+= 1
        reset("")
        return mount
    }

    mutating func reset(_ value: String) {
        revision &+= 1
        committed = value as NSString
    }

    mutating func edit(_ value: String, marked: Bool) -> UInt64? {
        guard !marked, value != committed as String else { return nil }
        reset(value)
        return revision
    }
}

@MainActor
private final class SearchField: NSSearchField, NSSearchFieldDelegate {
    var changed: SearchChanged?
    var session = SearchSession()
    private var syncing = false

    override init(frame: NSRect) {
        super.init(frame: frame)
        controlSize = .large
        font = .systemFont(ofSize: 13)
        setAccessibilityLabel("搜索")
        delegate = self
        target = self
        action = #selector(publish)
        sendsSearchStringImmediately = true
    }

    required init?(coder: NSCoder) { fatalError() }

    private var editor: NSTextView? { currentEditor() as? NSTextView }

    // MyGo reorders native views by removing and reinserting their parents.
    // AppKit ends field editing *before* viewWillMove when that happens.
    // Only resume an edit interrupted by a reparent in this same event.
    private var ending: (revision: UInt64, range: NSRange)?

    override func textDidEndEditing(_ notification: Notification) {
        if !syncing, let editor = notification.object as? NSTextView, !editor.hasMarkedText() {
            ending = (session.revision, editor.selectedRange())
            DispatchQueue.main.async { [weak self] in self?.ending = nil }
        }
        super.textDidEndEditing(notification)
    }

    override func viewWillMove(toWindow newWindow: NSWindow?) {
        if newWindow == nil, let window, let edit = ending {
            ending = nil
            DispatchQueue.main.async { [weak self, weak window] in
                guard let self, let window, self.window === window, window.isKeyWindow,
                      session.revision == edit.revision, isEnabled, !isHiddenOrHasHiddenAncestor,
                      editor == nil, NSMaxRange(edit.range) <= session.committed.length else { return }
                window.makeFirstResponder(self)
                editor?.setSelectedRange(edit.range)
            }
        }
        super.viewWillMove(toWindow: newWindow)
    }

    func sync(_ placeholder: String, value: String, covered: Bool, dark: Bool, reset: Bool) {
        syncing = true
        defer { syncing = false }
        if reset || covered || !isEnabled || session.committed as String != value {
            session.reset(value)
            if let editor {
                editor.inputContext?.discardMarkedText()
                if reset || covered { abortEditing() }
            }
            stringValue = value
        }
        if placeholderString != placeholder { placeholderString = placeholder }
        let name: NSAppearance.Name = dark ? .darkAqua : .aqua
        if appearance?.name != name { appearance = NSAppearance(named: name) }
        if isEnabled == covered { isEnabled = !covered }
        if isHidden != covered { isHidden = covered }
    }

    func detach() {
        sync("", value: "", covered: true, dark: false, reset: true)
    }

    // The cancel button can send an action without a text-change notification.
    @objc private func publish() {
        guard isEnabled, !syncing else { return }
        let value = editor?.string ?? stringValue
        if let revision = session.edit(value, marked: editor?.hasMarkedText() == true) {
            changed?(revision)
        }
    }

    func controlTextDidChange(_ notification: Notification) { publish() }

    func control(_ control: NSControl, textView: NSTextView, doCommandBy command: Selector) -> Bool {
        guard command == #selector(NSResponder.cancelOperation(_:)), !textView.hasMarkedText() else {
            return false
        }
        if textView.string.isEmpty {
            window?.makeFirstResponder(nil)
        } else {
            stringValue = ""
            textView.string = ""
            publish()
        }
        return true
    }

    func focusSearch() {
        guard isEnabled, !isHiddenOrHasHiddenAncestor, editor?.hasMarkedText() != true else { return }
        selectText(nil)
    }
}

// The window owns the field even between MyGo mounts. The class object
// supplies a process-stable, unique association key.
private var searchKey: UnsafeRawPointer {
    UnsafeRawPointer(Unmanaged.passUnretained(SearchField.self as AnyObject).toOpaque())
}

@MainActor
private func searchField(_ raw: UnsafeMutableRawPointer) -> SearchField {
    Unmanaged<SearchField>.fromOpaque(raw).takeUnretainedValue()
}

@MainActor
@_cdecl("utsuri_search_lookup")
public func searchLookup(_ raw: UnsafeMutableRawPointer) -> UnsafeMutableRawPointer? {
    let window = Unmanaged<NSWindow>.fromOpaque(raw).takeUnretainedValue()
    guard let field = objc_getAssociatedObject(window, searchKey) as? SearchField else { return nil }
    return Unmanaged.passUnretained(field).toOpaque()
}

@MainActor
@_cdecl("utsuri_search_create")
public func searchCreate(_ raw: UnsafeMutableRawPointer, _ changed: @escaping SearchChanged) -> UnsafeMutableRawPointer {
    let window = Unmanaged<NSWindow>.fromOpaque(raw).takeUnretainedValue()
    let field = SearchField(frame: .zero)
    field.changed = changed
    objc_setAssociatedObject(window, searchKey, field, .OBJC_ASSOCIATION_RETAIN_NONATOMIC)
    return Unmanaged.passUnretained(field).toOpaque()
}

@MainActor
@_cdecl("utsuri_search_mount")
public func searchMount(_ raw: UnsafeMutableRawPointer) -> UInt64 {
    let field = searchField(raw)
    field.detach()
    return field.session.attach()
}

@MainActor
@_cdecl("utsuri_search_sync")
public func searchSync(_ raw: UnsafeMutableRawPointer, _ mount: UInt64, _ placeholder: UnsafePointer<CChar>,
                       _ value: UnsafePointer<CChar>, _ covered: Bool, _ dark: Bool, _ reset: Bool) {
    guard searchField(raw).session.mount == mount else { return }
    searchField(raw).sync(String(cString: placeholder), value: String(cString: value),
                          covered: covered, dark: dark, reset: reset)
}

@MainActor
@_cdecl("utsuri_search_current")
public func searchCurrent(_ raw: UnsafeMutableRawPointer, _ revision: UInt64) -> Bool {
    let field = searchField(raw)
    return field.isEnabled && field.session.revision == revision
}

@MainActor
@_cdecl("utsuri_search_text")
public func searchText(_ raw: UnsafeMutableRawPointer) -> UnsafePointer<CChar>? {
    searchField(raw).session.committed.utf8String
}

@MainActor
@_cdecl("utsuri_search_focus")
public func searchFocus(_ raw: UnsafeMutableRawPointer) { searchField(raw).focusSearch() }

@MainActor
@_cdecl("utsuri_search_detach")
public func searchDetach(_ raw: UnsafeMutableRawPointer, _ mount: UInt64) {
    let field = searchField(raw)
    if field.session.mount == mount { field.detach() }
}
