# BatteryTray

A small Windows tray app that shows the battery level of your connected wireless devices: headphones, earbuds, keyboards, mice and speakers, over Bluetooth or a supported USB receiver.

Website: https://q9kawaii.github.io/battery-tray/

## Features

- Tray icon shows the lowest battery level among your devices, colored green, amber or red
- Hover for a summary, right-click for a per-device list
- Notification when a device drops to 20 percent
- Starts with Windows (toggle in the tray menu)
- Single executable, no installer, no admin rights, no telemetry
- Check for updates from the tray menu; updates are verified and installed in place
- Shows connected devices only, refreshes every five minutes and uses negligible CPU and memory

## Supported devices

BatteryTray reads these sources:

- Classic Bluetooth devices that report battery over the Hands-Free profile (most headphones and earbuds)
- Bluetooth LE devices with the standard Battery Service (most keyboards and mice)
- Selected 2.4 GHz USB receivers through the vendor protocol: HyperX Pulsefire Haste 2 Wireless and Haste 2 Core Wireless mice, HyperX Cloud Stinger 2 Wireless and Cloud II Wireless headsets

Other 2.4 GHz USB receivers use proprietary protocols and are not supported yet; support is added per device. A Bluetooth device appears only while it is connected, and a receiver device only while it is switched on and in range.

## Install

1. Download `BatteryTray.exe` from the [latest release](https://github.com/Q9Kawaii/battery-tray/releases/latest).
2. Run it. The icon appears in the taskbar tray (it may be inside the overflow area; drag it onto the taskbar to keep it visible).

The executable is not code-signed, so Windows SmartScreen may show a warning. Choose More info, then Run anyway.

To check what is detected from a terminal:

```
BatteryTray.exe --list
```

## Updates

Right-click the tray icon and choose Check for updates. BatteryTray contacts GitHub only at that moment, verifies the download against the published SHA-256 checksum, replaces itself and restarts. It makes no other network connections.

## Uninstall

Right-click the tray icon, untick Start with Windows, choose Quit, then delete the executable.

## Build from source

Requires Go 1.26 or later.

```
cd app
./build.ps1
```

The output is `app/dist/BatteryTray.exe`.

## License

MIT
