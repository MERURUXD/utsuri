import AppKit

struct DanmakuState: Decodable, Equatable {
    struct Candidate: Decodable, Equatable {
        let key: Int64
        let label: String
    }

    let show: Bool
    let area, scale, opacity: Int
    let fixed, merge: Bool
    let title, detail, failure: String
    let loading, online, refresh, manual: Bool
    let candidates: [Candidate]?
}

final class DanmakuPanel: PlaybackPanel {
    private let stack = NSStackView()
    private let heading = NSTextField(labelWithString: "")
    private let detail = NSTextField(labelWithString: "")
    private let failure = NSTextField(labelWithString: "")
    private let spinner = NSProgressIndicator()
    private let search = NSButton(title: "选择弹幕…", target: nil, action: nil)
    private let refresh = NSButton(title: "重新获取", target: nil, action: nil)
    private let restore = NSButton(title: "恢复自动匹配", target: nil, action: nil)
    private let settings = NSButton(title: "弹幕设置…", target: nil, action: nil)
    private let candidates = NSPopUpButton(frame: .zero, pullsDown: true)
    private let show = NSSwitch()
    private let fixed = NSSwitch()
    private let merge = NSSwitch()
    private let area = NSSegmentedControl(labels: ["25%", "50%", "75%", "100%"],
                                          trackingMode: .selectOne, target: nil, action: nil)
    private let scale = PercentSlider()
    private let opacity = PercentSlider()
    private var styleLabels: [NSTextField] = []
    private var data: DanmakuState?

    override var controls: [NSControl] {
        [show, settings, candidates, search, refresh, restore, area, scale, opacity, fixed, merge]
    }

    override func loadView() {
        view = NSView()
        stack.orientation = .vertical
        stack.alignment = .leading
        stack.spacing = 10
        stack.translatesAutoresizingMaskIntoConstraints = false
        view.addSubview(stack)
        NSLayoutConstraint.activate([
            stack.leadingAnchor.constraint(equalTo: view.leadingAnchor, constant: 16),
            stack.topAnchor.constraint(equalTo: view.topAnchor, constant: 16),
            stack.widthAnchor.constraint(equalToConstant: 340),
        ])
        toggle(show, "显示弹幕", .showDanmaku)
        separator()
        spinner.style = .spinning
        spinner.controlSize = .small
        spinner.isDisplayedWhenStopped = false
        spinner.setAccessibilityLabel("正在获取弹幕")
        heading.font = .systemFont(ofSize: 13, weight: .medium)
        heading.lineBreakMode = .byTruncatingMiddle
        heading.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)
        heading.setContentHuggingPriority(.defaultLow, for: .horizontal)
        row([heading, spinner, settings])
        detail.font = .monospacedDigitSystemFont(ofSize: 12, weight: .regular)
        detail.textColor = .labelColor
        failure.font = .systemFont(ofSize: 12)
        failure.textColor = .systemRed
        for label in [detail, failure] {
            stack.addArrangedSubview(label)
            label.widthAnchor.constraint(equalTo: stack.widthAnchor).isActive = true
        }
        for (button, action) in [(search, Action.danmakuSearch), (refresh, .danmakuRefresh),
                                 (restore, .danmakuRestore), (settings, .danmakuSettings)] {
            button.controlSize = .small
            button.bezelStyle = .push
            bind(button, action, label: button.title)
        }
        candidates.controlSize = .small
        candidates.setAccessibilityLabel("候选弹幕")
        candidates.menu?.autoenablesItems = false
        row([candidates, search, refresh, restore, NSView()])
        separator()
        area.controlSize = .small
        area.segmentDistribution = .fillEqually
        area.widthAnchor.constraint(equalToConstant: 230).isActive = true
        bind(area, .danmakuArea, label: "显示区域")
        row([styleLabel("显示区域"), NSView(), area])
        slider(scale, "字号", .danmakuScale, min: 50, max: 200)
        slider(opacity, "不透明度", .danmakuOpacity, min: 20, max: 100)
        toggle(fixed, "显示固定弹幕", .danmakuFixed)
        toggle(merge, "合并重复弹幕", .danmakuMerge)
    }

    private func bind(_ control: NSControl, _ action: Action, label: String) {
        control.tag = Int(action.rawValue)
        control.target = self
        control.action = #selector(changed)
        control.setAccessibilityLabel(label)
    }

    private func row(_ views: [NSView]) {
        let line = NSStackView(views: views)
        line.orientation = .horizontal
        line.alignment = .centerY
        line.spacing = 8
        stack.addArrangedSubview(line)
        line.widthAnchor.constraint(equalTo: stack.widthAnchor).isActive = true
    }

    private func separator() {
        let rule = NSBox()
        rule.boxType = .separator
        stack.addArrangedSubview(rule)
        rule.widthAnchor.constraint(equalTo: stack.widthAnchor).isActive = true
    }

    private func toggle(_ control: NSSwitch, _ name: String, _ action: Action) {
        bind(control, action, label: name)
        let label = control === show ? NSTextField(labelWithString: name) : styleLabel(name)
        if control === show {
            label.font = .systemFont(ofSize: 14, weight: .semibold)
        } else {
            control.controlSize = .small
        }
        row([label, NSView(), control])
    }

    private func styleLabel(_ name: String) -> NSTextField {
        let label = NSTextField(labelWithString: name)
        styleLabels.append(label)
        return label
    }

    private func slider(_ control: PercentSlider, _ name: String, _ action: Action, min: Double, max: Double) {
        bind(control, action, label: name)
        control.minValue = min
        control.maxValue = max
        control.isContinuous = true
        control.widthAnchor.constraint(equalToConstant: 178).isActive = true
        control.label.font = .monospacedDigitSystemFont(ofSize: 12, weight: .regular)
        control.label.textColor = .labelColor
        control.label.alignment = .right
        control.label.widthAnchor.constraint(equalToConstant: 44).isActive = true
        row([styleLabel(name), NSView(), control.label, control])
    }

    override func update(_ value: PopoverState) {
        guard let state = value.danmaku else { return }
        _ = view
        let old = data
        data = state
        heading.stringValue = state.title
        heading.toolTip = state.title
        detail.stringValue = state.detail
        detail.isHidden = state.detail.isEmpty
        failure.stringValue = state.failure
        failure.isHidden = state.failure.isEmpty
        if state.loading { spinner.startAnimation(nil) } else { spinner.stopAnimation(nil) }
        search.isHidden = !state.online
        refresh.isHidden = !state.refresh
        refresh.isEnabled = !state.loading
        refresh.title = state.failure.isEmpty ? "重新获取" : "重试"
        refresh.setAccessibilityLabel(refresh.title)
        restore.isHidden = !state.manual
        restore.isEnabled = !state.loading
        candidates.isHidden = state.candidates?.isEmpty != false
        if state.candidates != old?.candidates {
            candidates.removeAllItems()
            candidates.addItem(withTitle: "候选弹幕")
            for option in state.candidates ?? [] {
                let item = NSMenuItem(title: option.label, action: #selector(chooseCandidate), keyEquivalent: "")
                item.target = self
                item.representedObject = NSNumber(value: option.key)
                candidates.menu?.addItem(item)
            }
        }
        show.state = state.show ? .on : .off
        fixed.state = state.fixed ? .on : .off
        merge.state = state.merge ? .on : .off
        area.selectedSegment = state.area / 25 - 1
        scale.display(state.scale)
        opacity.display(state.opacity)
        for control in [area, scale, opacity, fixed, merge] as [NSControl] { control.isEnabled = state.show }
        for label in styleLabels { label.textColor = state.show ? .labelColor : .disabledControlTextColor }
        if let responder = view.window?.firstResponder as? NSControl,
           !responder.isEnabled || responder.isHiddenOrHasHiddenAncestor {
            view.window?.makeFirstResponder(show)
        }
        resize(width: 372, height: stack.fittingSize.height + 32)
    }

    @objc private func chooseCandidate(_ sender: NSMenuItem) {
        guard let key = sender.representedObject as? NSNumber else { return }
        emit(.danmakuCandidate, key.int64Value)
    }

    @objc private func changed(_ sender: NSControl) {
        guard sender.isEnabled && !sender.isHiddenOrHasHiddenAncestor else { return }
        if let toggle = sender as? NSSwitch {
            emit(toggle.item, toggle.state == .on ? 1 : 0)
        } else if sender === area && area.selectedSegment >= 0 {
            emit(.danmakuArea, Int64(area.selectedSegment + 1) * 25)
        } else if let slider = sender as? PercentSlider {
            slider.displayLabel()
            if !slider.dragging { emit(slider.item, Int64(slider.percent)) }
        } else {
            emit(sender.item)
        }
    }

    override func keyDown(_ key: UInt16, on control: NSControl) -> Bool {
        if let slider = control as? PercentSlider {
            switch key {
            case 123, 125: slider.doubleValue -= 5
            case 124, 126: slider.doubleValue += 5
            case 115: slider.doubleValue = slider.minValue
            case 119: slider.doubleValue = slider.maxValue
            default: return super.keyDown(key, on: control)
            }
            changed(slider)
            return true
        }
        if control === area {
            switch key {
            case 123, 125: area.selectedSegment = max(0, area.selectedSegment - 1)
            case 124, 126: area.selectedSegment = min(area.segmentCount - 1, area.selectedSegment + 1)
            case 115: area.selectedSegment = 0
            case 119: area.selectedSegment = area.segmentCount - 1
            default: return super.keyDown(key, on: control)
            }
            changed(area)
            return true
        }
        return super.keyDown(key, on: control)
    }
}

// The label follows the thumb continuously. Commit once on mouse-up so
// dragging does not rewrite the settings file for every tracking event.
private final class PercentSlider: NSSlider {
    let label = NSTextField(labelWithString: "")
    private(set) var dragging = false
    var percent: Int { dragging ? Int((doubleValue / 5).rounded()) * 5 : Int(doubleValue.rounded()) }

    func display(_ percent: Int) {
        guard !dragging else { return }
        doubleValue = Double(percent)
        displayLabel()
    }

    func displayLabel() {
        label.stringValue = "\(percent)%"
        setAccessibilityValueDescription(label.stringValue)
    }

    override func mouseDown(with event: NSEvent) {
        guard isEnabled else { return }
        let before = percent
        let start = convert(event.locationInWindow, from: nil)
        let thumb = knob
        dragging = true
        super.mouseDown(with: event)
        if let up = NSApp?.currentEvent, up.type == .leftMouseUp, up.window === window,
           !up.modifierFlags.contains(.option),
           let value = releaseValue(from: start, thumb: thumb, to: convert(up.locationInWindow, from: nil)) {
            doubleValue = value
        }
        doubleValue = Double(percent)
        dragging = false
        displayLabel()
        if before != percent && isEnabled { sendAction(action, to: target) }
    }
}
