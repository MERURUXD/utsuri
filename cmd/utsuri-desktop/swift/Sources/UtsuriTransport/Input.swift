import AppKit

final class BarView: NSView {
    weak var host: Transport?
    var interactive = false {
        didSet { if !interactive { lastPress = nil } }
    }
    private var lastPress: TimeInterval?

    override func hitTest(_ point: NSPoint) -> NSView? {
        // A pointer move can wake the bar just before the press. AppKit
        // sets alphaValue to 1 straight away, ahead of the visible fade.
        let opacity = layer?.presentation()?.opacity ?? Float(alphaValue)
        guard interactive, opacity >= 0.5, let hit = super.hitTest(point) else { return nil }
        // A first click on the movie may have revealed a control under
        // the pointer. Let the movie receive both halves of that double click.
        if let event = NSApp?.currentEvent, event.type == .leftMouseDown {
            if event.clickCount == 2, event.timestamp - (lastPress ?? 0) > NSEvent.doubleClickInterval {
                return nil
            }
            if event.clickCount == 1 { lastPress = event.timestamp }
        }
        return hit
    }

    override func updateTrackingAreas() {
        super.updateTrackingAreas()
        for area in trackingAreas { removeTrackingArea(area) }
        addTrackingArea(NSTrackingArea(rect: .zero,
            options: [.mouseMoved, .mouseEnteredAndExited, .activeInKeyWindow, .inVisibleRect],
            owner: self, userInfo: nil))
    }

    override func mouseEntered(with event: NSEvent) { mouseMoved(with: event) }

    override func mouseMoved(with event: NSEvent) {
        guard interactive, let host else { return }
        host.emit(.activity)
        host.moved(to: host.body.convert(event.locationInWindow, from: nil))
    }

    override func mouseExited(with event: NSEvent) { host?.clearHint() }
}

final class BarButton: NSButton {
    weak var host: Transport?
    var name = ""
    var pointSize: CGFloat = 14
    private var current = ""

    func symbol(_ name: String, fallback: String = "") {
        guard current != name else { return }
        current = name
        let image = NSImage(systemSymbolName: name, accessibilityDescription: self.name)
            ?? NSImage(systemSymbolName: fallback, accessibilityDescription: self.name)
        self.image = image?.withSymbolConfiguration(.init(pointSize: pointSize, weight: .medium))
        imagePosition = image == nil ? .noImage : .imageOnly
    }

    override var acceptsFirstResponder: Bool { isEnabled }

    override func keyDown(with event: NSEvent) { host?.key(event, on: self) }
    override func keyUp(with event: NSEvent) { host?.surface?.keyUp(with: event) }

    override func mouseDown(with event: NSEvent) {
        // A transient popover may close just before AppKit sends this
        // same press to the button. The press has already toggled it.
        if let (action, time) = host?.closingPress, action == item && time == event.timestamp {
            host?.closingPress = nil
            return
        }
        host?.track(self) { super.mouseDown(with: event) }
    }
}

final class BarSlider: NSSlider {
    weak var host: Transport?

    override var acceptsFirstResponder: Bool { isEnabled }

    override func keyDown(with event: NSEvent) { host?.key(event, on: self) }
    override func keyUp(with event: NSEvent) { host?.surface?.keyUp(with: event) }

    override func mouseDown(with event: NSEvent) {
        let start = convert(event.locationInWindow, from: nil)
        let thumb = knob
        host?.track(self) {
            super.mouseDown(with: event)
            guard let up = NSApp?.currentEvent, up.type == .leftMouseUp, up.window === window,
                  !up.modifierFlags.contains(.option) else { return }
            finishDrag(from: start, thumb: thumb, to: convert(up.locationInWindow, from: nil))
        }
    }

    func finishDrag(from start: NSPoint, thumb: NSRect, to end: NSPoint) {
        guard let value = releaseValue(from: start, thumb: thumb, to: end) else { return }
        doubleValue = value
        host?.pressed(self)
    }

    func step(_ key: UInt16) -> Bool {
        let small = item == .volume ? 1 : maxValue / 100
        let large = item == .volume ? 10.0 : 60
        switch key {
        case 123, 125: doubleValue -= small // Left, Down
        case 124, 126: doubleValue += small // Right, Up
        case 116: doubleValue += large // Page Up
        case 121: doubleValue -= large // Page Down
        case 115: doubleValue = minValue // Home
        case 119: doubleValue = maxValue // End
        default: return false
        }
        host?.pressed(self)
        return true
    }
}

extension NSSlider {
    var knob: NSRect {
        (cell as? NSSliderCell)?.knobRect(flipped: isFlipped) ?? .zero
    }

    var travel: NSRect {
        bounds.insetBy(dx: knob.width / 2, dy: 0)
    }

    func fraction(at x: CGFloat) -> Double {
        let track = travel
        return min(1, max(0, (x - track.minX) / max(track.width, 1)))
    }

    // When drag events coalesce, AppKit can send the previous drag value
    // on mouse-up. Respect where on the thumb the user grabbed it.
    func releaseValue(from start: NSPoint, thumb: NSRect, to end: NSPoint) -> Double? {
        let range = maxValue - minValue
        guard range > 0, abs(end.x - start.x) > 1 else { return nil }
        let offset = thumb.contains(start) ? start.x - thumb.midX : 0
        let target = fraction(at: end.x - offset)
        guard abs(target - (doubleValue - minValue) / range) * travel.width > 0.5 else { return nil }
        return minValue + target * range
    }
}

extension Transport {
    func focus(_ action: Action) {
        guard let window = parent?.window else { return }
        let inside = controls.contains { $0 === window.firstResponder }
        if action == .none {
            if inside { window.makeFirstResponder(surface ?? parent) }
            return
        }
        if !inside, let responder = window.firstResponder as? NSView {
            surface = responder
        }
        if let next = controls.first(where: { $0.item.rawValue >= action.rawValue && $0.isEnabled }) {
            window.makeFirstResponder(next)
        }
    }

    func key(_ event: NSEvent, on sender: NSControl) {
        emit(.activity)
        let mods = event.modifierFlags.intersection([.shift, .option, .command, .control])
        let key = event.keyCode
        if key == 48 && mods.subtracting(.shift).isEmpty {
            let enabled = controls.filter(\.isEnabled)
            guard let index = enabled.firstIndex(of: sender) else { return }
            let next = index + (mods.contains(.shift) ? -1 : 1)
            if enabled.indices.contains(next) {
                emit(.blur)
                focus(enabled[next].item)
            } else {
                focus(.none)
                emit(.backFocus)
            }
            return
        }
        if mods.isEmpty {
            if let slider = sender as? BarSlider, slider.step(key) { return }
            if let button = sender as? BarButton {
                let choice = [.speed, .upscale, .tracks, .danmaku, .episodes].contains(button.item)
                if key == 36 || key == 76 || key == 49 || choice && (key == 125 || key == 126) {
                    button.performClick(nil)
                    return
                }
            }
        }
        // Space on sliders and playback shortcuts still belong to MyGo.
        surface?.keyDown(with: event)
    }
}
