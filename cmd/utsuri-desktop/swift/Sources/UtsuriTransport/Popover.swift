import AppKit

struct PopoverState: Decodable {
    let id, generation: UInt64
    let episodes: EpisodeList?
    let danmaku: DanmakuState?

    var action: Action? {
        switch (episodes, danmaku) {
        case (.some, nil): .episodes
        case (nil, .some): .danmaku
        default: nil
        }
    }
}

extension Transport {
    func present(_ value: PopoverState) -> Bool {
        guard let state, state.available, state.visible, state.generation == value.generation,
              let action = value.action, state.active == action, value.id != 0,
              let button = control(action), let window = bar.window, window.isVisible else { return false }
        // A dismissal can be in the Go event queue when a data refresh
        // arrives. Let that dismissal run without showing the panel again.
        if dismissed == value.id { return true }
        if let panel = popover?.contentViewController as? PlaybackPanel, panel.id == value.id {
            panel.update(value)
            return true
        }
        closePopover()
        let panel: PlaybackPanel = action == .episodes
            ? EpisodePanel(host: self, id: value.id, trigger: action)
            : DanmakuPanel(host: self, id: value.id, trigger: action)
        let popup = NSPopover()
        popup.behavior = .transient
        popup.appearance = bar.appearance
        popup.animates = !NSWorkspace.shared.accessibilityDisplayShouldReduceMotion
        popup.delegate = panel
        popup.setAccessibilityLabel(action == .episodes ? "选集" : "弹幕")
        panel.update(value)
        popup.contentViewController = panel
        popover = popup

        // Anchor above the timeline, on the bar itself. AppKit follows
        // that view through window resizing and changes of screen scale.
        let frame = button.convert(button.bounds, to: bar)
        let rect = NSRect(x: frame.minX, y: bar.bounds.maxY - 1, width: frame.width, height: 1)
        popup.show(relativeTo: rect, of: bar, preferredEdge: .maxY)
        guard popover === popup, popup.isShown else {
            if popover === popup { closePopover() }
            return false
        }
        panel.listen()
        return true
    }

    func closePopover() {
        guard let popup = popover else { return }
        (popup.contentViewController as? PlaybackPanel)?.stop()
        popover = nil
        popup.delegate = nil
        // A departing file must leave neither controls nor a fade-out
        // window over its replacement.
        popup.animates = false
        popup.close()
    }
}

@MainActor
class PlaybackPanel: NSViewController, NSPopoverDelegate {
    private weak var host: Transport?
    let id: UInt64
    let trigger: Action
    private var monitor: Any?
    private var returnTo: Action = .none

    init(host: Transport, id: UInt64, trigger: Action) {
        self.host = host
        self.id = id
        self.trigger = trigger
        super.init(nibName: nil, bundle: nil)
    }

    required init?(coder: NSCoder) { nil }

    var controls: [NSControl] { [] }
    var entry: NSControl? { controls.first }
    func update(_ value: PopoverState) {}

    func resize(width: CGFloat, height: CGFloat) {
        let size = NSSize(width: width, height: ceil(height))
        if let popup = host?.popover, popup.contentViewController === self, popup.isShown {
            if popup.contentSize != size { popup.contentSize = size }
        } else if view.frame.size != size {
            view.setFrameSize(size)
        }
    }

    func emit(_ action: Action, _ value: Int64 = 0) {
        guard let host, host.popover?.contentViewController === self else { return }
        host.emit(action, value, popover: id)
    }

    func popoverDidShow(_ notification: Notification) {
        guard host?.popover?.contentViewController === self else { return }
        view.window?.makeFirstResponder(entry)
    }

    func popoverWillClose(_ notification: Notification) {
        stop()
        guard let host, host.popover?.contentViewController === self else { return }
        if let event = NSApp?.currentEvent, event.type == .leftMouseDown, event.window === host.bar.window {
            host.closingPress = (trigger, event.timestamp)
        }
        host.dismissed = id
        host.popover = nil
        host.emit(.dismiss, Int64(returnTo.rawValue), popover: id)
    }

    override func cancelOperation(_ sender: Any?) {
        dismiss(returningTo: trigger)
    }

    private func dismiss(returningTo action: Action) {
        guard let popup = host?.popover, popup.contentViewController === self else { return }
        returnTo = action
        popup.performClose(nil)
    }

    // Escape and Tab can arrive in either window during the responder
    // handoff. Limit the monitor to this popover and its own player.
    func listen() {
        monitor = NSEvent.addLocalMonitorForEvents(matching: .keyDown) { [weak self] event in
            guard let self, let window = event.window,
                  window === self.view.window || window === self.host?.bar.window else { return event }
            return self.handle(event) ? nil : event
        }
    }

    func stop() {
        if let monitor {
            NSEvent.removeMonitor(monitor)
            self.monitor = nil
        }
    }

    func tabTarget(from current: NSResponder?, reverse: Bool) -> NSControl? {
        let enabled = controls.filter { $0.isEnabled && !$0.isHiddenOrHasHiddenAncestor }
        guard let index = enabled.firstIndex(where: { $0 === current }) else { return nil }
        let next = index + (reverse ? -1 : 1)
        return enabled.indices.contains(next) ? enabled[next] : nil
    }

    private func handle(_ event: NSEvent) -> Bool {
        let mods = event.modifierFlags.intersection([.shift, .option, .command, .control])
        let key = event.keyCode
        if key == 48 && mods.subtracting(.shift).isEmpty {
            let reverse = mods.contains(.shift)
            if let window = view.window, let next = tabTarget(from: window.firstResponder, reverse: reverse),
               window.makeFirstResponder(next) {
                return true
            }
            dismiss(returningTo: reverse ? trigger : Action(rawValue: trigger.rawValue + 1) ?? trigger)
            return true
        }
        guard mods.isEmpty else { return false }
        if key == 53 {
            cancelOperation(nil)
            return true
        }
        let responder = view.window?.firstResponder as? NSControl ?? entry
        if let responder, responder.isEnabled, keyDown(key, on: responder) { return true }
        // Do not let an arrow or Space propagate to the video while the
        // popover window is still becoming key.
        return event.window === host?.bar.window && [36, 49, 76, 123, 124, 125, 126].contains(key)
    }

    func keyDown(_ key: UInt16, on control: NSControl) -> Bool {
        if key == 36 || key == 76 || key == 49 {
            if let button = control as? NSButton {
                button.performClick(nil)
                return true
            }
            if let toggle = control as? NSSwitch {
                toggle.state = toggle.state == .on ? .off : .on
                toggle.sendAction(toggle.action, to: toggle.target)
                return true
            }
        }
        return false
    }
}
