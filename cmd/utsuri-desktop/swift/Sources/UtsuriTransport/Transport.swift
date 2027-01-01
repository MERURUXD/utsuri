import AppKit

@MainActor
final class Transport: NSObject {
    weak var parent: NSView?
    weak var surface: NSResponder?
    let send: (Int32, UInt64, Int64, Int32, Int32, Int32, Int32, UInt64) -> Void
    let bar = BarView(frame: NSRect(x: 0, y: 0, width: 864, height: 112))
    let body = NSView()
    let elapsed = NSTextField(labelWithString: "")
    let remaining = NSTextField(labelWithString: "")
    let timeline = BarSlider()
    let volume = BarSlider()
    let hint = Hint()
    var controls: [NSControl] = []
    var state: BarState?
    var popover: NSPopover?
    var dismissed: UInt64?
    var closingPress: (Action, TimeInterval)?
    private(set) var tracking: Action = .none
    private var cancelled = false
    private var position: Double = 0
    var actual: Double = 0
    private var longClock: Bool?
    var hover: Action = .none
    var hoverX: CGFloat = 0
    var hintTask: Task<Void, Never>?
    private var bottom: NSLayoutConstraint?
    private var background: NSView?

    init(parent: NSView, send: @escaping (Int32, UInt64, Int64, Int32, Int32, Int32, Int32, UInt64) -> Void) {
        self.parent = parent
        surface = parent.window?.firstResponder
        self.send = send
        super.init()
        bar.host = self
        bar.translatesAutoresizingMaskIntoConstraints = false
        bar.appearance = NSAppearance(named: .darkAqua)
        bar.setAccessibilityElement(true)
        bar.setAccessibilityLabel("播放控制")
        bar.setAccessibilityRole(.group)
        body.frame = bar.bounds
        body.autoresizingMask = [.width, .height]
        for field in [elapsed, remaining] {
            field.font = .monospacedDigitSystemFont(ofSize: 13, weight: .medium)
            field.textColor = .white
            body.addSubview(field)
        }
        remaining.alignment = .right
        add(timeline, .seek, "播放位置")
        add(.mute, "静音", 14, 42, size: 17)
        add(volume, .volume, "音量")
        volume.frame = NSRect(x: 58, y: 23, width: 110, height: 25)
        volume.maxValue = 100
        add(.speed, "倍速", 173, 60)
        add(.previous, "上一集", 297, 40, "backward.end.fill", size: 17)
        add(.rewind, "后退", 347, 48, size: 21)
        add(.play, "播放或暂停", 404, 56, size: 27)
        add(.forward, "前进", 469, 48, size: 21)
        add(.next, "下一集", 527, 40, "forward.end.fill", size: 17)
        add(.danmaku, "弹幕", 584, 52)
        add(.upscale, "超分", 636, 72)
        add(.tracks, "字幕和音轨", 708, 44, "captions.bubble", size: 19)
        add(.episodes, "选集", 754, 44, "list.bullet", size: 19)
        add(.fullscreen, "全屏", 802, 44, size: 17)
        setTime(position: 0, duration: 0, actual: 0)
        NSWorkspace.shared.notificationCenter.addObserver(
            self, selector: #selector(updateMaterial),
            name: NSWorkspace.accessibilityDisplayOptionsDidChangeNotification, object: nil)
        updateMaterial()
    }

    @objc private func updateMaterial() {
        background?.removeFromSuperview()
        body.removeFromSuperview()
        let workspace = NSWorkspace.shared
        let view: NSView
        if workspace.accessibilityDisplayShouldReduceTransparency || workspace.accessibilityDisplayShouldIncreaseContrast {
            let solid = NSView(frame: bar.bounds)
            solid.wantsLayer = true
            solid.layer?.backgroundColor = NSColor.black.cgColor
            solid.layer?.cornerRadius = 30
            solid.addSubview(body)
            view = solid
        } else if #available(macOS 26.0, *) {
            let glass = NSGlassEffectView(frame: bar.bounds)
            glass.style = .regular
            glass.cornerRadius = 30
            glass.contentView = body
            view = glass
        } else {
            let effect = NSVisualEffectView(frame: bar.bounds)
            effect.material = .hudWindow
            effect.state = .active
            effect.blendingMode = .withinWindow
            effect.wantsLayer = true
            effect.layer?.cornerRadius = 30
            effect.layer?.masksToBounds = true
            effect.addSubview(body)
            view = effect
        }
        view.autoresizingMask = [.width, .height]
        bar.addSubview(view)
        background = view
    }

    private func add(_ slider: BarSlider, _ action: Action, _ label: String) {
        slider.host = self
        slider.isContinuous = true
        slider.trackFillColor = .white
        slider.minValue = 0
        slider.tag = Int(action.rawValue)
        slider.target = self
        slider.action = #selector(pressed)
        slider.setAccessibilityLabel(label)
        body.addSubview(slider)
        controls.append(slider)
    }

    private func add(_ action: Action, _ label: String, _ x: CGFloat, _ width: CGFloat,
                     _ symbol: String? = nil, size: CGFloat = 14) {
        let button = BarButton(frame: NSRect(x: x, y: 12, width: width, height: 46))
        button.host = self
        button.name = label
        button.pointSize = size
        button.title = label
        button.font = .systemFont(ofSize: 14, weight: .semibold)
        button.bezelStyle = .toolbar
        button.showsBorderOnlyWhileMouseInside = true
        button.contentTintColor = .white
        button.tag = Int(action.rawValue)
        button.target = self
        button.action = #selector(pressed)
        button.setAccessibilityLabel(label)
        if let symbol { button.symbol(symbol) }
        body.addSubview(button)
        controls.append(button)
    }

    func control(_ action: Action) -> NSControl? {
        controls.first { $0.item == action }
    }

    func display(_ new: BarState) {
        guard let parent else { return }
        let old = state
        state = new
        if !new.visible || !new.available || old?.active != new.active || new.generation != old?.generation {
            closePopover()
        }
        if new.generation != old?.generation || !new.available {
            cancelTracking()
            focus(.none)
        }
        if new.active != .none || !new.visible || new.generation != old?.generation {
            clearHint()
        }
        for case let button as BarButton in controls {
            switch button.item {
            case .mute:
                button.symbol(new.volume > 0 ? "speaker.wave.2.fill" : "speaker.slash.fill")
            case .speed:
                button.title = new.speed
                button.setAccessibilityValue(new.speed)
            case .previous:
                button.isEnabled = new.previous
            case .rewind:
                button.symbol("gobackward.\(new.seekStep)", fallback: "gobackward")
            case .play:
                button.symbol(new.playing ? "pause.fill" : "play.fill")
                button.setAccessibilityValue(new.playing ? "正在播放" : "已暂停")
            case .forward:
                button.symbol("goforward.\(new.seekStep)", fallback: "goforward")
            case .next:
                button.isEnabled = new.next
            case .upscale:
                button.isEnabled = new.shaders
                button.title = new.tier
                button.setAccessibilityValue(new.tier)
            case .fullscreen:
                button.symbol(new.fullscreen ? "arrow.down.right.and.arrow.up.left" : "arrow.up.left.and.arrow.down.right")
            default:
                break
            }
            button.highlight(new.active == button.item)
        }
        if tracking != .volume { volume.doubleValue = new.volume }
        if bar.superview == nil && new.available {
            bar.alphaValue = 0
            parent.addSubview(bar, positioned: .above, relativeTo: nil)
            let bottom = bar.bottomAnchor.constraint(equalTo: parent.bottomAnchor, constant: -new.bottom + 16)
            self.bottom = bottom
            NSLayoutConstraint.activate([
                bar.widthAnchor.constraint(equalToConstant: 864),
                bar.heightAnchor.constraint(equalToConstant: 112),
                bar.centerXAnchor.constraint(equalTo: parent.centerXAnchor),
                bottom,
            ])
            parent.layoutSubtreeIfNeeded()
        }
        bar.isHidden = !new.available
        bar.interactive = new.visible
        if !new.visible { focus(.none) }
        if old?.visible != new.visible || old?.bottom != new.bottom || old?.available != new.available {
            let animate = new.available && !NSWorkspace.shared.accessibilityDisplayShouldReduceMotion
            NSAnimationContext.runAnimationGroup { context in
                context.duration = animate ? 0.24 : 0
                context.timingFunction = CAMediaTimingFunction(name: .easeOut)
                bar.animator().alphaValue = new.visible ? 1 : 0
                bottom?.animator().constant = -new.bottom + (new.visible ? 0 : 16)
            }
        }
    }

    func setTime(position: Int64, duration: Int64, actual: Int64) {
        self.position = Double(max(0, position)) / 1e9
        self.actual = Double(actual) / 1e9
        let long = max(position, duration) >= 3_600_000_000_000
        if long != longClock {
            longClock = long
            let width: CGFloat = long ? 80 : 55
            elapsed.frame = NSRect(x: 23, y: 71, width: width, height: 20)
            remaining.frame = NSRect(x: 841 - width, y: 71, width: width, height: 20)
            timeline.frame = NSRect(x: width + 21, y: 70, width: 822 - 2 * width, height: 25)
        }
        timeline.isEnabled = duration > 0
        // Keep the platform slider and its accessibility range in seconds.
        timeline.maxValue = duration > 0 ? Double(duration) / 1e9 : 1
        if tracking != .seek { timeline.doubleValue = self.position }
        updateClocks()
        if hover == .seek { preview() }
    }

    func updateClocks() {
        let now = clock(timeline.isEnabled ? timeline.doubleValue : position)
        let left = timeline.isEnabled ? "−" + clock(timeline.maxValue - timeline.doubleValue) : "–:––"
        if elapsed.stringValue != now {
            elapsed.stringValue = now
            timeline.setAccessibilityValueDescription(now)
        }
        if remaining.stringValue != left { remaining.stringValue = left }
    }

    func emit(_ action: Action, _ value: Int64 = 0, frame: NSRect = .zero, popover: UInt64 = 0) {
        guard let state, state.available else { return }
        send(action.rawValue, state.generation, value, Int32(frame.minX), Int32(body.bounds.height - frame.maxY),
             Int32(frame.width), Int32(frame.height), popover)
    }

    // AppKit's tracking loop can outlive the file, even the whole player.
    // Ignore a release belonging to an old file and restore the new value.
    func track(_ sender: NSControl, run: () -> Void) {
        guard sender.isEnabled, state?.visible == true else { return }
        clearHint()
        tracking = sender.item
        let slider = sender is NSSlider
        if slider { focus(sender.item) }
        emit(slider ? .tracking : .activity, 1)
        run()
        if cancelled {
            timeline.doubleValue = position
            volume.doubleValue = state?.volume ?? 0
            updateClocks()
            cancelled = false
        } else if slider {
            if sender === volume { volume.doubleValue.round() }
            emit(.tracking, 0)
        }
        tracking = .none
        clearHint()
    }

    private func cancelTracking() {
        if tracking != .none {
            cancelled = true
            tracking = .none
        }
    }

    @objc func pressed(_ sender: NSControl) {
        guard !cancelled, sender.isEnabled, state?.available == true else { return }
        var value: Int64 = 0
        if sender === timeline {
            updateClocks()
            if tracking == .seek || hover == .seek { preview() }
            value = Int64((timeline.doubleValue * 1e9).rounded())
        } else if sender === volume {
            value = Int64(volume.doubleValue.rounded())
            if tracking == .volume || hover == .volume { showHint("\(value)%", at: volume.frame.midX) }
        } else {
            focus(sender.item)
        }
        emit(sender.item, value, frame: sender.frame)
    }

    func detach() {
        closePopover()
        dismissed = nil
        closingPress = nil
        focus(.none)
        clearHint()
        bar.removeFromSuperview()
        bottom = nil
        state = nil
        cancelTracking()
    }
}

extension NSControl {
    var item: Action { Action(rawValue: Int32(tag)) ?? .none }
}

func clock(_ time: Double) -> String {
    let seconds = Int64(max(0, time))
    if seconds >= 3600 {
        return String(format: "%lld:%02lld:%02lld", seconds / 3600, seconds / 60 % 60, seconds % 60)
    }
    return String(format: "%lld:%02lld", seconds / 60, seconds % 60)
}
