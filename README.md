# BatteryTray

A small Windows tray app that shows the battery level of your connected Bluetooth devices: headphones, earbuds, keyboards, mice and speakers.

Website: https://q9kawaii.github.io/battery-tray/

## Features

- Tray icon shows the lowest battery level among your devices, colored green, amber or red
- Hover for a summary, right-click for a per-device list
- Notification when a device drops to 20 percent
- Starts with Windows (toggle in the tray menu)
- Single executable, no installer, no admin rights, no network access, no telemetry
- Refreshes every two minutes and uses negligible CPU and memory

## Supported devices

BatteryTray reads two sources that Windows exposes:

- Classic Bluetooth devices that report battery over the Hands-Free profile (most headphones and earbuds)
- Bluetooth LE devices with the standard Battery Service (most keyboards and mice)

Devices that use a 2.4 GHz USB receiver are not Bluetooth devices and are usually not supported. If Windows Settings does not show a battery level for a device, BatteryTray cannot show one either.

## Install

1. Download `BatteryTray.exe` from the [latest release](https://github.com/Q9Kawaii/battery-tray/releases/latest).
2. Run it. The icon appears in the taskbar tray (it may be inside the overflow area; drag it onto the taskbar to keep it visible).

The executable is not code-signed, so Windows SmartScreen may show a warning. Choose More info, then Run anyway.

To check what is detected from a terminal:

```
BatteryTray.exe --list
```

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
