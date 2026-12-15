import AVFoundation
import Foundation
import PhotosUI
import UIKit
import UniformTypeIdentifiers

/// MyGo native iOS plugin bridging the shared App Group outbox (populated by
/// TailChat's pure-Swift ShareExtension) and UIApplication background tasks
/// while file transfers are active.
public final class MobileBridgePlugin: MyGoPlugin {
    private static let pluginID = "mobilebridge"
    private static let appGroupID = "group.dev.tailchat.shared"

    private var hasActiveTransfers = false
    private var bgTaskID: UIBackgroundTaskIdentifier = .invalid
    private var observers: [NSObjectProtocol] = []
    private var activeMediaPicker: AnyObject?

    public init() {
        let nc = NotificationCenter.default
        observers.append(
            nc.addObserver(
                forName: UIApplication.didEnterBackgroundNotification,
                object: nil,
                queue: .main
            ) { [weak self] _ in
                self?.onDidEnterBackground()
            }
        )
        observers.append(
            nc.addObserver(
                forName: UIApplication.willEnterForegroundNotification,
                object: nil,
                queue: .main
            ) { [weak self] _ in
                self?.endBackgroundTaskIfNeeded()
            }
        )
    }

    deinit {
        let nc = NotificationCenter.default
        for token in observers {
            nc.removeObserver(token)
        }
        endBackgroundTaskIfNeeded()
    }

    public func call(_ method: String, _ args: [String: Any], _ reply: @escaping PluginReply) {
        switch method {
        case "drainOutbox":
            let items = drainAppGroupOutbox()
            reply(.success(items))

        case "setActiveTransfers":
            let active = (args["active"] as? Bool) ?? false
            hasActiveTransfers = active
            if !active {
                endBackgroundTaskIfNeeded()
            }
            reply(.success(nil))

        case "startForeground", "updateForeground", "stopForeground":
            // Android-specific foreground notification methods are no-ops on iOS.
            reply(.success(nil))

        case "getDeviceModel":
            reply(.success(UIDevice.current.model))

        case "installAPK":
            reply(.failure(PluginFailure("Unavailable", "APK installation is Android-only")))

        case "scanQRCode":
            presentQRScanner(reply: reply)

        case "takePhoto":
            presentCameraCapture(reply: reply)

        case "pickPhotoLibrary":
            presentPhotoLibraryPicker(reply: reply)

        default:
            reply(.failure(PluginFailure("UnknownMethod", method)))
        }
    }

    private func presentQRScanner(reply: @escaping PluginReply) {
        #if targetEnvironment(simulator)
        reply(.failure(PluginFailure("Unavailable", "Camera unavailable on iOS Simulator")))
        return
        #else
        guard AVCaptureDevice.default(for: .video) != nil else {
            reply(.failure(PluginFailure("Unavailable", "Camera unavailable on this device")))
            return
        }

        switch AVCaptureDevice.authorizationStatus(for: .video) {
        case .authorized:
            showQRScannerController(reply: reply)

        case .notDetermined:
            AVCaptureDevice.requestAccess(for: .video) { [weak self] granted in
                DispatchQueue.main.async {
                    guard let self else {
                        reply(.failure(PluginFailure("Unavailable", "Camera unavailable")))
                        return
                    }
                    if granted {
                        self.showQRScannerController(reply: reply)
                    } else {
                        reply(.failure(PluginFailure("Unavailable", "Camera permission denied")))
                    }
                }
            }

        case .denied, .restricted:
            reply(.failure(PluginFailure("Unavailable", "Camera permission denied")))

        @unknown default:
            reply(.failure(PluginFailure("Unavailable", "Camera unavailable")))
        }
        #endif
    }

    private func showQRScannerController(reply: @escaping PluginReply) {
        DispatchQueue.main.async {
            let scannerVC = QRScannerViewController(reply: reply)
            scannerVC.modalPresentationStyle = .pageSheet
            if let sheet = scannerVC.sheetPresentationController {
                sheet.detents = [.large()]
            }
            scannerVC.presentationController?.delegate = scannerVC

            if let presenter = Self.topMostViewController(),
               !presenter.isBeingPresented,
               !presenter.isBeingDismissed {
                presenter.present(scannerVC, animated: true)
            } else {
                PluginHost.present(scannerVC)
            }
        }
    }

    private static func topMostViewController() -> UIViewController? {
        let activeScene = UIApplication.shared.connectedScenes
            .compactMap { $0 as? UIWindowScene }
            .first { $0.activationState == .foregroundActive }
            ?? UIApplication.shared.connectedScenes
                .compactMap { $0 as? UIWindowScene }
                .first
        let keyWindow = activeScene?.windows.first(where: { $0.isKeyWindow })
            ?? activeScene?.windows.first
        var top = keyWindow?.rootViewController
        while let presented = top?.presentedViewController {
            top = presented
        }
        return top
    }

    private func onDidEnterBackground() {
        guard hasActiveTransfers, bgTaskID == .invalid else { return }
        bgTaskID = UIApplication.shared.beginBackgroundTask(withName: "dev.tailchat.transfer") { [weak self] in
            self?.endBackgroundTaskIfNeeded()
        }
    }

    private func endBackgroundTaskIfNeeded() {
        guard bgTaskID != .invalid else { return }
        let taskID = bgTaskID
        bgTaskID = .invalid
        UIApplication.shared.endBackgroundTask(taskID)
    }

    /// Reads outbox/<uuid>/manifest.json entries written by ShareExtension,
    /// copies staged files into the app's local caches directory so they outlive
    /// outbox cleanup, removes the consumed outbox directories, and returns the
    /// SharePayload array to Go.
    private func drainAppGroupOutbox() -> [[String: Any]] {
        let fm = FileManager.default
        guard let containerURL = fm.containerURL(
            forSecurityApplicationGroupIdentifier: Self.appGroupID
        ) else {
            return []
        }

        let outboxURL = containerURL.appendingPathComponent("outbox", isDirectory: true)
        guard let subdirs = try? fm.contentsOfDirectory(
            at: outboxURL,
            includingPropertiesForKeys: [.isDirectoryKey],
            options: [.skipsHiddenFiles]
        ) else {
            return []
        }

        let stagingRoot = fm.temporaryDirectory.appendingPathComponent("tailchat-inbox", isDirectory: true)
        try? fm.createDirectory(at: stagingRoot, withIntermediateDirectories: true)

        var results: [[String: Any]] = []
        for dir in subdirs.sorted(by: { $0.lastPathComponent < $1.lastPathComponent }) {
            let manifestURL = dir.appendingPathComponent("manifest.json")
            guard let data = try? Data(contentsOf: manifestURL),
                  let manifest = try? JSONSerialization.jsonObject(with: data) as? [String: Any] else {
                continue
            }

            let itemID = (manifest["id"] as? String) ?? dir.lastPathComponent
            let text = (manifest["text"] as? String) ?? ""
            let relFiles = (manifest["files"] as? [String]) ?? []

            var localFiles: [String] = []
            if !relFiles.isEmpty {
                let itemStageDir = stagingRoot.appendingPathComponent(itemID, isDirectory: true)
                try? fm.createDirectory(at: itemStageDir, withIntermediateDirectories: true)
                for rel in relFiles {
                    let safeName = (rel as NSString).lastPathComponent
                    guard !safeName.isEmpty, safeName != ".", safeName != ".." else { continue }
                    let src = dir.appendingPathComponent(safeName)
                    let dst = itemStageDir.appendingPathComponent(safeName)
                    if fm.fileExists(atPath: src.path) {
                        try? fm.removeItem(at: dst)
                        if (try? fm.copyItem(at: src, to: dst)) != nil {
                            localFiles.append(dst.path)
                        }
                    }
                }
            }

            var payload: [String: Any] = [
                "id": itemID,
                "files": localFiles,
                "source": "ios_share_extension"
            ]
            if !text.isEmpty {
                payload["text"] = text
            }
            results.append(payload)

            try? fm.removeItem(at: dir)
        }
        return results
    }
}

/// Minimalist optical QR code scanner view controller using AVFoundation.
private final class QRScannerViewController: UIViewController,
    AVCaptureMetadataOutputObjectsDelegate,
    UIAdaptivePresentationControllerDelegate
{
    private static let canvasBackground = UIColor(
        red: 6.0 / 255.0,
        green: 7.0 / 255.0,
        blue: 10.0 / 255.0,
        alpha: 1.0
    )
    private static let viewfinderSize: CGFloat = 232.0
    private static let cornerRadius: CGFloat = 20.0
    private static let cornerArmLength: CGFloat = 18.0
    private static let bracketStrokeWidth: CGFloat = 2.5

    private let reply: PluginReply
    private let session = AVCaptureSession()
    private let sessionQueue = DispatchQueue(label: "dev.tailchat.qrscanner.session")
    private let feedbackGenerator = UINotificationFeedbackGenerator()

    private var videoDevice: AVCaptureDevice?
    private var previewLayer: AVCaptureVideoPreviewLayer?
    private let scrimLayer = CAShapeLayer()
    private let bracketLayer = CAShapeLayer()

    private let closeButton = UIButton(type: .system)
    private let torchButton = UIButton(type: .system)
    private lazy var torchContainer = Self.makeFloatingOrb(button: torchButton)
    private let subtitleLabel = UILabel()

    private var didComplete = false
    private var isTorchOn = false

    init(reply: @escaping PluginReply) {
        self.reply = reply
        super.init(nibName: nil, bundle: nil)
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    deinit {
        let captureSession = session
        sessionQueue.async {
            if captureSession.isRunning {
                captureSession.stopRunning()
            }
        }
    }

    override var preferredStatusBarStyle: UIStatusBarStyle {
        .lightContent
    }

    override func viewDidLoad() {
        super.viewDidLoad()
        view.backgroundColor = Self.canvasBackground
        feedbackGenerator.prepare()

        setupPreviewAndOverlayLayers()
        setupControls()
        configureAndStartCaptureSession()
    }

    override func viewDidLayoutSubviews() {
        super.viewDidLayoutSubviews()
        previewLayer?.frame = view.bounds
        layoutOpticalFrame()
    }

    override func viewDidDisappear(_ animated: Bool) {
        super.viewDidDisappear(animated)
        if isBeingDismissed && !didComplete {
            completeOnce(.success(["cancelled": true]))
        }
    }

    func presentationControllerDidDismiss(_ presentationController: UIPresentationController) {
        completeOnce(.success(["cancelled": true]))
    }

    private func setupPreviewAndOverlayLayers() {
        let preview = AVCaptureVideoPreviewLayer(session: session)
        preview.videoGravity = .resizeAspectFill
        preview.frame = view.bounds
        view.layer.addSublayer(preview)
        previewLayer = preview

        scrimLayer.fillRule = .evenOdd
        scrimLayer.fillColor = UIColor.black.withAlphaComponent(0.36).cgColor
        view.layer.addSublayer(scrimLayer)

        bracketLayer.fillColor = UIColor.clear.cgColor
        bracketLayer.strokeColor = UIColor.white.cgColor
        bracketLayer.lineWidth = Self.bracketStrokeWidth
        bracketLayer.lineCap = .round
        bracketLayer.lineJoin = .round
        view.layer.addSublayer(bracketLayer)
    }

    private func setupControls() {
        let symbolConfig = UIImage.SymbolConfiguration(pointSize: 16, weight: .semibold)
        let isZH = Self.isChineseLocale()

        closeButton.setImage(UIImage(systemName: "xmark", withConfiguration: symbolConfig), for: .normal)
        closeButton.tintColor = .white
        closeButton.accessibilityLabel = isZH ? "关闭" : "Close"
        closeButton.addTarget(self, action: #selector(didTapClose), for: .touchUpInside)
        let closeContainer = Self.makeFloatingOrb(button: closeButton)

        torchButton.setImage(UIImage(systemName: "flashlight.off.fill", withConfiguration: symbolConfig), for: .normal)
        torchButton.tintColor = .white
        torchButton.accessibilityLabel = isZH ? "手电筒" : "Flashlight"
        torchButton.addTarget(self, action: #selector(didTapTorch), for: .touchUpInside)
        torchContainer.isHidden = true

        subtitleLabel.translatesAutoresizingMaskIntoConstraints = false
        subtitleLabel.text = isZH ? "对准电脑端 TailChat 二维码" : "Align TailChat QR code within frame"
        subtitleLabel.font = .systemFont(ofSize: 15, weight: .medium)
        subtitleLabel.textColor = UIColor.white.withAlphaComponent(0.92)
        subtitleLabel.textAlignment = .center
        subtitleLabel.numberOfLines = 2
        subtitleLabel.layer.shadowColor = UIColor.black.cgColor
        subtitleLabel.layer.shadowOpacity = 0.45
        subtitleLabel.layer.shadowRadius = 4
        subtitleLabel.layer.shadowOffset = CGSize(width: 0, height: 1)

        view.addSubview(closeContainer)
        view.addSubview(torchContainer)
        view.addSubview(subtitleLabel)

        let centerYOffset = Self.viewfinderSize * 0.5 + 28.0
        NSLayoutConstraint.activate([
            closeContainer.topAnchor.constraint(equalTo: view.safeAreaLayoutGuide.topAnchor, constant: 16),
            closeContainer.leadingAnchor.constraint(equalTo: view.safeAreaLayoutGuide.leadingAnchor, constant: 20),

            torchContainer.topAnchor.constraint(equalTo: view.safeAreaLayoutGuide.topAnchor, constant: 16),
            torchContainer.trailingAnchor.constraint(equalTo: view.safeAreaLayoutGuide.trailingAnchor, constant: -20),

            subtitleLabel.centerXAnchor.constraint(equalTo: view.centerXAnchor),
            subtitleLabel.topAnchor.constraint(equalTo: view.centerYAnchor, constant: centerYOffset),
            subtitleLabel.leadingAnchor.constraint(greaterThanOrEqualTo: view.safeAreaLayoutGuide.leadingAnchor, constant: 28),
            subtitleLabel.trailingAnchor.constraint(lessThanOrEqualTo: view.safeAreaLayoutGuide.trailingAnchor, constant: -28),
        ])
    }

    private func layoutOpticalFrame() {
        let bounds = view.bounds
        let size = Self.viewfinderSize
        let scanRect = CGRect(
            x: (bounds.width - size) * 0.5,
            y: (bounds.height - size) * 0.5,
            width: size,
            height: size
        )

        let scrimPath = UIBezierPath(rect: bounds)
        scrimPath.append(UIBezierPath(roundedRect: scanRect, cornerRadius: Self.cornerRadius))
        scrimLayer.frame = bounds
        scrimLayer.path = scrimPath.cgPath

        let r = Self.cornerRadius
        let arm = Self.cornerArmLength
        let minX = scanRect.minX
        let maxX = scanRect.maxX
        let minY = scanRect.minY
        let maxY = scanRect.maxY

        let brackets = UIBezierPath()
        // Top-left bracket
        brackets.move(to: CGPoint(x: minX, y: minY + r + arm))
        brackets.addLine(to: CGPoint(x: minX, y: minY + r))
        brackets.addArc(
            withCenter: CGPoint(x: minX + r, y: minY + r),
            radius: r,
            startAngle: .pi,
            endAngle: 1.5 * .pi,
            clockwise: true
        )
        brackets.addLine(to: CGPoint(x: minX + r + arm, y: minY))

        // Top-right bracket
        brackets.move(to: CGPoint(x: maxX - r - arm, y: minY))
        brackets.addLine(to: CGPoint(x: maxX - r, y: minY))
        brackets.addArc(
            withCenter: CGPoint(x: maxX - r, y: minY + r),
            radius: r,
            startAngle: 1.5 * .pi,
            endAngle: 2.0 * .pi,
            clockwise: true
        )
        brackets.addLine(to: CGPoint(x: maxX, y: minY + r + arm))

        // Bottom-right bracket
        brackets.move(to: CGPoint(x: maxX, y: maxY - r - arm))
        brackets.addLine(to: CGPoint(x: maxX, y: maxY - r))
        brackets.addArc(
            withCenter: CGPoint(x: maxX - r, y: maxY - r),
            radius: r,
            startAngle: 0,
            endAngle: 0.5 * .pi,
            clockwise: true
        )
        brackets.addLine(to: CGPoint(x: maxX - r - arm, y: maxY))

        // Bottom-left bracket
        brackets.move(to: CGPoint(x: minX + r + arm, y: maxY))
        brackets.addLine(to: CGPoint(x: minX + r, y: maxY))
        brackets.addArc(
            withCenter: CGPoint(x: minX + r, y: maxY - r),
            radius: r,
            startAngle: 0.5 * .pi,
            endAngle: .pi,
            clockwise: true
        )
        brackets.addLine(to: CGPoint(x: minX, y: maxY - r - arm))

        bracketLayer.frame = bounds
        bracketLayer.path = brackets.cgPath
    }

    private func configureAndStartCaptureSession() {
        sessionQueue.async { [weak self] in
            guard let self else { return }
            guard let device = AVCaptureDevice.default(.builtInWideAngleCamera, for: .video, position: .back)
                ?? AVCaptureDevice.default(for: .video),
                  let input = try? AVCaptureDeviceInput(device: device) else {
                DispatchQueue.main.async {
                    self.dismissAndComplete(.failure(PluginFailure("Unavailable", "Camera unavailable")))
                }
                return
            }

            self.session.beginConfiguration()
            if self.session.canSetSessionPreset(.high) {
                self.session.sessionPreset = .high
            }
            guard self.session.canAddInput(input) else {
                self.session.commitConfiguration()
                DispatchQueue.main.async {
                    self.dismissAndComplete(.failure(PluginFailure("Unavailable", "Camera input unavailable")))
                }
                return
            }
            self.session.addInput(input)

            let metadataOutput = AVCaptureMetadataOutput()
            guard self.session.canAddOutput(metadataOutput) else {
                self.session.commitConfiguration()
                DispatchQueue.main.async {
                    self.dismissAndComplete(.failure(PluginFailure("Unavailable", "QR metadata output unavailable")))
                }
                return
            }
            self.session.addOutput(metadataOutput)
            metadataOutput.setMetadataObjectsDelegate(self, queue: .main)
            if metadataOutput.availableMetadataObjectTypes.contains(.qr) {
                metadataOutput.metadataObjectTypes = [.qr]
            }
            self.session.commitConfiguration()

            let hasTorch = device.hasTorch
            DispatchQueue.main.async {
                self.videoDevice = device
                self.torchContainer.isHidden = !hasTorch
            }

            if !self.session.isRunning {
                self.session.startRunning()
            }
        }
    }

    func metadataOutput(
        _ output: AVCaptureMetadataOutput,
        didOutput metadataObjects: [AVMetadataObject],
        from connection: AVCaptureConnection
    ) {
        guard !didComplete else { return }
        for case let codeObject as AVMetadataMachineReadableCodeObject in metadataObjects {
            guard codeObject.type == .qr,
                  let raw = codeObject.stringValue?.trimmingCharacters(in: .whitespacesAndNewlines),
                  !raw.isEmpty else {
                continue
            }
            feedbackGenerator.notificationOccurred(.success)
            dismissAndComplete(.success(["code": raw]))
            return
        }
    }

    @objc private func didTapClose() {
        dismissAndComplete(.success(["cancelled": true]))
    }

    @objc private func didTapTorch() {
        guard let device = videoDevice, device.hasTorch else { return }
        do {
            try device.lockForConfiguration()
            if device.torchMode == .on {
                device.torchMode = .off
                isTorchOn = false
            } else {
                try device.setTorchModeOn(level: AVCaptureDevice.maxAvailableTorchLevel)
                isTorchOn = true
            }
            device.unlockForConfiguration()
            updateTorchIcon()
        } catch {
            // Ignore transient torch configuration errors.
        }
    }

    private func updateTorchIcon() {
        let symbolConfig = UIImage.SymbolConfiguration(pointSize: 16, weight: .semibold)
        let name = isTorchOn ? "flashlight.on.fill" : "flashlight.off.fill"
        torchButton.setImage(UIImage(systemName: name, withConfiguration: symbolConfig), for: .normal)
        torchButton.tintColor = isTorchOn ? .systemYellow : .white
    }

    private func dismissAndComplete(_ result: Result<Any?, PluginFailure>) {
        guard !didComplete else { return }
        didComplete = true
        stopSession()

        if presentingViewController != nil {
            dismiss(animated: true) { [reply] in
                reply(result)
            }
        } else {
            reply(result)
        }
    }

    private func completeOnce(_ result: Result<Any?, PluginFailure>) {
        guard !didComplete else { return }
        didComplete = true
        stopSession()
        reply(result)
    }

    private func stopSession() {
        let device = videoDevice
        let captureSession = session
        sessionQueue.async {
            if let device, device.hasTorch, device.torchMode != .off {
                try? device.lockForConfiguration()
                device.torchMode = .off
                device.unlockForConfiguration()
            }
            if captureSession.isRunning {
                captureSession.stopRunning()
            }
        }
    }

    private static func makeFloatingOrb(button: UIButton) -> UIView {
        let container = UIView()
        container.translatesAutoresizingMaskIntoConstraints = false
        container.backgroundColor = UIColor.black.withAlphaComponent(0.32)
        container.layer.cornerRadius = 22
        container.layer.cornerCurve = .continuous
        container.layer.borderWidth = 1.0
        container.layer.borderColor = UIColor.white.withAlphaComponent(0.18).cgColor
        container.clipsToBounds = true

        let blur = UIVisualEffectView(effect: UIBlurEffect(style: .systemUltraThinMaterialDark))
        blur.translatesAutoresizingMaskIntoConstraints = false
        blur.isUserInteractionEnabled = false

        button.translatesAutoresizingMaskIntoConstraints = false

        container.addSubview(blur)
        container.addSubview(button)
        NSLayoutConstraint.activate([
            container.widthAnchor.constraint(equalToConstant: 44),
            container.heightAnchor.constraint(equalToConstant: 44),

            blur.topAnchor.constraint(equalTo: container.topAnchor),
            blur.leadingAnchor.constraint(equalTo: container.leadingAnchor),
            blur.trailingAnchor.constraint(equalTo: container.trailingAnchor),
            blur.bottomAnchor.constraint(equalTo: container.bottomAnchor),

            button.topAnchor.constraint(equalTo: container.topAnchor),
            button.leadingAnchor.constraint(equalTo: container.leadingAnchor),
            button.trailingAnchor.constraint(equalTo: container.trailingAnchor),
            button.bottomAnchor.constraint(equalTo: container.bottomAnchor),
        ])
        return container
    }

    private static func isChineseLocale() -> Bool {
        guard let preferred = Locale.preferredLanguages.first?.lowercased() else {
            return false
        }
        return preferred.hasPrefix("zh")
    }
}

extension MobileBridgePlugin {
    fileprivate func presentCameraCapture(reply: @escaping PluginReply) {
        #if targetEnvironment(simulator)
        reply(.failure(PluginFailure("Unavailable", "Camera unavailable on iOS Simulator")))
        return
        #else
        guard UIImagePickerController.isSourceTypeAvailable(.camera) else {
            reply(.failure(PluginFailure("Unavailable", "Camera unavailable on this device")))
            return
        }

        switch AVCaptureDevice.authorizationStatus(for: .video) {
        case .authorized:
            showCameraPicker(reply: reply)

        case .notDetermined:
            AVCaptureDevice.requestAccess(for: .video) { [weak self] granted in
                DispatchQueue.main.async {
                    guard let self else {
                        reply(.failure(PluginFailure("Unavailable", "Camera unavailable")))
                        return
                    }
                    if granted {
                        self.showCameraPicker(reply: reply)
                    } else {
                        reply(.failure(PluginFailure("PermissionDenied", "Camera permission denied")))
                    }
                }
            }

        case .denied, .restricted:
            reply(.failure(PluginFailure("PermissionDenied", "Camera permission denied")))

        @unknown default:
            reply(.failure(PluginFailure("Unavailable", "Camera unavailable")))
        }
        #endif
    }

    private func showCameraPicker(reply: @escaping PluginReply) {
        DispatchQueue.main.async { [weak self] in
            guard let self else { return }
            let session = CameraCaptureSession(reply: reply) { [weak self] in
                self?.activeMediaPicker = nil
            }
            self.activeMediaPicker = session

            let picker = UIImagePickerController()
            picker.sourceType = .camera
            picker.mediaTypes = [UTType.image.identifier]
            picker.cameraCaptureMode = .photo
            picker.delegate = session
            picker.modalPresentationStyle = .fullScreen

            if let presenter = Self.topMostViewController(),
               !presenter.isBeingPresented,
               !presenter.isBeingDismissed {
                presenter.present(picker, animated: true)
            } else {
                PluginHost.present(picker)
            }
        }
    }

    fileprivate func presentPhotoLibraryPicker(reply: @escaping PluginReply) {
        DispatchQueue.main.async { [weak self] in
            guard let self else { return }
            let session = PhotoLibraryPickerSession(reply: reply) { [weak self] in
                self?.activeMediaPicker = nil
            }
            self.activeMediaPicker = session

            var config = PHPickerConfiguration()
            config.selectionLimit = 0 // multi-select
            config.filter = .any(of: [.images, .videos])
            config.preferredAssetRepresentationMode = .current

            let picker = PHPickerViewController(configuration: config)
            picker.delegate = session
            picker.presentationController?.delegate = session

            if let presenter = Self.topMostViewController(),
               !presenter.isBeingPresented,
               !presenter.isBeingDismissed {
                presenter.present(picker, animated: true)
            } else {
                PluginHost.present(picker)
            }
        }
    }
}

private final class CameraCaptureSession: NSObject, UIImagePickerControllerDelegate, UINavigationControllerDelegate {
    private var reply: PluginReply?
    private let onComplete: () -> Void

    init(reply: @escaping PluginReply, onComplete: @escaping () -> Void) {
        self.reply = reply
        self.onComplete = onComplete
    }

    func imagePickerControllerDidCancel(_ picker: UIImagePickerController) {
        picker.dismiss(animated: true) { [weak self] in
            self?.finish(.success(["paths": [String](), "cancelled": true]))
        }
    }

    func imagePickerController(
        _ picker: UIImagePickerController,
        didFinishPickingMediaWithInfo info: [UIImagePickerController.InfoKey: Any]
    ) {
        let image = (info[.originalImage] as? UIImage)?.normalizedOrientationImage()
        picker.dismiss(animated: true) { [weak self] in
            guard let self else { return }
            guard let image, let jpeg = image.jpegData(compressionQuality: 0.95) else {
                self.finish(.failure(PluginFailure("CameraError", "Failed to encode captured photo")))
                return
            }
            DispatchQueue.global(qos: .userInitiated).async {
                do {
                    let fm = FileManager.default
                    let dir = fm.temporaryDirectory.appendingPathComponent("tailchat-capture", isDirectory: true)
                    try fm.createDirectory(at: dir, withIntermediateDirectories: true)
                    let df = DateFormatter()
                    df.locale = Locale(identifier: "en_US_POSIX")
                    df.dateFormat = "yyyyMMdd-HHmmss"
                    let name = "photo-\(df.string(from: Date()))-\(UUID().uuidString.prefix(6)).jpg"
                    let dest = dir.appendingPathComponent(name)
                    try jpeg.write(to: dest, options: .atomic)
                    DispatchQueue.main.async {
                        self.finish(.success(["paths": [dest.path], "cancelled": false]))
                    }
                } catch {
                    DispatchQueue.main.async {
                        self.finish(.failure(PluginFailure("CameraError", error.localizedDescription)))
                    }
                }
            }
        }
    }

    private func finish(_ result: Result<Any?, PluginFailure>) {
        guard let r = reply else { return }
        reply = nil
        r(result)
        onComplete()
    }
}

private final class PhotoLibraryPickerSession: NSObject, PHPickerViewControllerDelegate, UIAdaptivePresentationControllerDelegate {
    private var reply: PluginReply?
    private let onComplete: () -> Void

    init(reply: @escaping PluginReply, onComplete: @escaping () -> Void) {
        self.reply = reply
        self.onComplete = onComplete
    }

    func presentationControllerDidDismiss(_ presentationController: UIPresentationController) {
        finish(.success(["paths": [String](), "cancelled": true]))
    }

    func picker(_ picker: PHPickerViewController, didFinishPicking results: [PHPickerResult]) {
        picker.dismiss(animated: true)
        if results.isEmpty {
            finish(.success(["paths": [String](), "cancelled": true]))
            return
        }

        let group = DispatchGroup()
        let lock = NSLock()
        var orderedPaths = Array<String?>(repeating: nil, count: results.count)
        let batchDir = FileManager.default.temporaryDirectory
            .appendingPathComponent("tailchat-picker", isDirectory: true)
            .appendingPathComponent(UUID().uuidString, isDirectory: true)
        try? FileManager.default.createDirectory(at: batchDir, withIntermediateDirectories: true)

        for (index, item) in results.enumerated() {
            let provider = item.itemProvider
            let typeID: String
            if provider.hasItemConformingToTypeIdentifier(UTType.movie.identifier) {
                typeID = UTType.movie.identifier
            } else if provider.hasItemConformingToTypeIdentifier(UTType.image.identifier) {
                typeID = UTType.image.identifier
            } else if let first = provider.registeredTypeIdentifiers.first {
                typeID = first
            } else {
                continue
            }

            group.enter()
            provider.loadFileRepresentation(forTypeIdentifier: typeID) { url, _ in
                defer { group.leave() }
                guard let srcURL = url else { return }
                let fm = FileManager.default
                let itemDir = batchDir.appendingPathComponent("\(index)", isDirectory: true)
                try? fm.createDirectory(at: itemDir, withIntermediateDirectories: true)
                var baseName = srcURL.lastPathComponent
                if baseName.isEmpty {
                    let ext = UTType(typeID)?.preferredFilenameExtension ?? "bin"
                    baseName = "media-\(index + 1).\(ext)"
                }
                let destURL = itemDir.appendingPathComponent(baseName)
                try? fm.removeItem(at: destURL)
                do {
                    try fm.copyItem(at: srcURL, to: destURL)
                    lock.lock()
                    orderedPaths[index] = destURL.path
                    lock.unlock()
                } catch {
                    // Best effort: skip unreadable asset without aborting other selections.
                }
            }
        }

        group.notify(queue: .main) { [weak self] in
            let paths = orderedPaths.compactMap { $0 }
            if paths.isEmpty {
                self?.finish(.failure(PluginFailure("PickerError", "Failed to load selected photos or videos")))
            } else {
                self?.finish(.success(["paths": paths, "cancelled": false]))
            }
        }
    }

    private func finish(_ result: Result<Any?, PluginFailure>) {
        guard let r = reply else { return }
        reply = nil
        r(result)
        onComplete()
    }
}

private extension UIImage {
    func normalizedOrientationImage() -> UIImage {
        if imageOrientation == .up {
            return self
        }
        let format = UIGraphicsImageRendererFormat()
        format.scale = scale
        let renderer = UIGraphicsImageRenderer(size: size, format: format)
        return renderer.image { _ in
            draw(in: CGRect(origin: .zero, size: size))
        }
    }
}
