import AppKit

// A sibling of the glass so that the timestamp can extend past either
// end of the track, without creating a second window in full screen.
final class Hint: NSVisualEffectView {
    let label = NSTextField(labelWithString: "")

    init() {
        super.init(frame: .zero)
        material = .toolTip
        state = .active
        appearance = NSAppearance(named: .darkAqua)
        blendingMode = .withinWindow
        wantsLayer = true
        layer?.masksToBounds = true
        layer?.cornerRadius = 16
        label.font = .monospacedDigitSystemFont(ofSize: 13, weight: .semibold)
        label.textColor = .white
        addSubview(label)
        setAccessibilityElement(false)
    }

    required init?(coder: NSCoder) { nil }

    override func hitTest(_ point: NSPoint) -> NSView? { nil }
}

extension Transport {
    func clearHint() {
        hintTask?.cancel()
        hintTask = nil
        hover = .none
        hint.removeFromSuperview()
    }

    func moved(to point: NSPoint) {
        guard state?.active == Action.none else { return }
        let control = controls.first { $0.frame.contains(point) && $0.isEnabled }
        if hover != (control?.item ?? .none) {
            clearHint()
            guard let control else { return }
            hover = control.item
            if let button = control as? BarButton {
                hintTask = Task { [weak self, weak button] in
                    try? await Task.sleep(for: .milliseconds(550))
                    guard !Task.isCancelled, let button else { return }
                    self?.showHint(button.name, at: button.frame.midX)
                }
            }
        }
        if hover == .seek {
            hoverX = point.x - timeline.frame.minX
            preview()
        }
        if hover == .volume { showHint("\(Int(volume.doubleValue.rounded()))%", at: volume.frame.midX) }
    }

    func preview() {
        guard timeline.isEnabled else { return }
        let track = timeline.travel
        let fraction = tracking == .seek ? timeline.doubleValue / timeline.maxValue : timeline.fraction(at: hoverX)
        let to = fraction * timeline.maxValue
        var text = clock(to)
        let distance = to - actual
        if distance > 1 { text += "　往后 " + clock(distance) }
        if distance < -1 { text += "　往前 " + clock(-distance) }
        showHint(text, at: timeline.frame.minX + track.minX + fraction * track.width)
    }

    func showHint(_ text: String, at x: CGFloat) {
        guard state?.visible == true, state?.active == Action.none, let parent else { return }
        if hint.superview == nil { parent.addSubview(hint, positioned: .above, relativeTo: nil) }
        hint.label.stringValue = text
        hint.label.sizeToFit()
        let width = hint.label.frame.width + 32
        let center = body.convert(NSPoint(x: x, y: body.bounds.height + 24), to: parent)
        let left = min(parent.bounds.width - width - 16, max(16, center.x - width / 2))
        hint.frame = NSRect(x: left, y: center.y - 16, width: width, height: 32).integral
        hint.label.setFrameOrigin(NSPoint(x: 16, y: (32 - hint.label.frame.height) / 2))
    }
}
