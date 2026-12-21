using System.Drawing.Drawing2D;
using SigmaShake.Desktop.Core;
using SigmaShake.Desktop.Integration;

namespace SigmaShake.Desktop.Ui;

internal static class TrayPulse
{
    public static bool ShouldPulse(int pendingCount) => pendingCount > 0;

    public static bool ShowsRed(bool pulseEnabled, bool phaseIsRedTick)
        => pulseEnabled && phaseIsRedTick;
}

public sealed class TrayController
{
    private const int MaxTooltipLength = 63;

    private const int PulseIntervalMs = 700;

    private readonly Action<string?> _onAction;
    private readonly NotifyIcon _notifyIcon;
    private bool _disposed;

    private readonly Icon _normalIcon;
    private readonly Icon _attentionIcon;

    private System.Windows.Forms.Timer? _pulseTimer;
    private bool _pulseShowsRed;

    private string? _balloonClickAction;

    public TrayController(Action<string?> onAction)
    {
        _onAction = onAction;

        _normalIcon = LoadTrayIcon();
        _attentionIcon = BuildAttentionIcon();

        _notifyIcon = new NotifyIcon
        {
            Icon = _normalIcon,
            Visible = true,
            Text = "SigmaShake Desktop",
        };

        _notifyIcon.DoubleClick += (_, _) => Dispatch("open");

        _notifyIcon.BalloonTipClicked += (_, _) =>
        {
            var action = _balloonClickAction;
            _balloonClickAction = null;
            if (action is not null)
            {
                Dispatch(action);
            }
        };

        ToastNotifier.Activate = Dispatch;
    }

    public void Refresh(TrayMenuState state)
    {
        if (_disposed)
        {
            return;
        }

        ContextMenuStrip strip;
        try
        {
            strip = BuildStrip(Menus.BuildTrayMenu(state));
        }
        catch (Exception ex)
        {
            Logging.Log($"TrayController.Refresh build failed: {ex}");
            return;
        }

        var previous = _notifyIcon.ContextMenuStrip;
        _notifyIcon.ContextMenuStrip = strip;
        previous?.Dispose();

        if (state.Update is { } update)
        {
            var versionTag = string.IsNullOrEmpty(update.Version) ? "" : $" v{update.Version}";
            SetTooltip($"Update ready{versionTag}");
        }
        else if (state.PendingCount > 0)
        {
            var word = state.PendingCount == 1 ? "approval" : "approvals";
            SetTooltip($"SigmaShake Desktop - {state.PendingCount} pending {word}");
        }
        else if (ProtectionTooltip(state.Protection) is { } tip)
        {
            SetTooltip(tip);
        }
        else if (MemoryProtectionTooltip(state.MemoryProtection) is { } memTip)
        {
            SetTooltip(memTip);
        }
        else
        {
            SetTooltip("SigmaShake Desktop");
        }
    }

    private static string? ProtectionTooltip(ProtectionStatus? p)
    {
        if (p is null || !p.Present) return null;
        if (p.IsTamper) return "Config Guard: AI-agent config tamper detected";
        if (p.Status == "attention") return "Config Guard: protected config changed - review";
        if (!p.Enabled || p.Status == "disabled") return "Config Guard: off";
        if (p.Status == "protected") return "Config Guard: protected";
        return null;
    }

    private static string? MemoryProtectionTooltip(MemoryProtectionStatus? m)
    {
        if (m is null || !m.Present) return null;
        if (m.IsTamper) return "Memory Guard: AI-agent memory tamper detected";
        if (m.Status == "attention") return "Memory Guard: protected memory changed - review";
        if (!m.Enabled || m.Status == "disabled") return "Memory Guard: off";
        if (m.Status == "protected") return "Memory Guard: protected";
        return null;
    }

    private ContextMenuStrip BuildStrip(IReadOnlyList<TrayMenuItem> items)
    {
        var strip = new ContextMenuStrip();
        foreach (var item in items)
        {
            switch (item)
            {
                case TrayDivider:
                    strip.Items.Add(new ToolStripSeparator());
                    break;
                case TrayButton button:
                    {
                        var menuItem = new ToolStripMenuItem(button.Label)
                        {
                            Enabled = button.Enabled,
                        };
                        var action = button.Action;
                        menuItem.Tag = action;
                        menuItem.Click += (_, _) => Dispatch(action);
                        strip.Items.Add(menuItem);
                        break;
                    }
            }
        }

        InsertNotificationsItem(strip);
        return strip;
    }

    internal const string NotificationsToggleAction = "notifications-toggle";

    private void InsertNotificationsItem(ContextMenuStrip strip)
    {
        var item = new ToolStripMenuItem("Show notifications")
        {
            Checked = NotificationPreference.IsEnabled(),
            CheckOnClick = false,
            ToolTipText = NotificationPreference.SecurityAlertsNote,
            AccessibleDescription = NotificationPreference.SecurityAlertsNote,
        };
        item.Click += (_, _) => Dispatch(NotificationsToggleAction);

        var feedbackAt = strip.Items.Cast<ToolStripItem>().ToList()
            .FindIndex(i => i.Tag is "feedback");
        strip.Items.Insert(feedbackAt > 0 ? feedbackAt - 1 : strip.Items.Count, item);
    }

    private void Dispatch(string? action)
    {
        try
        {
            _onAction(action);
        }
        catch (Exception ex)
        {
            Logging.Log($"TrayController: action '{action}' threw: {ex}");
        }
    }

    public void SetTooltip(string text)
    {
        if (_disposed)
        {
            return;
        }

        var trimmed = text.Length <= MaxTooltipLength ? text : text[..MaxTooltipLength];
        try
        {
            _notifyIcon.Text = trimmed;
        }
        catch (Exception ex)
        {
            Logging.Log($"TrayController.SetTooltip failed: {ex}");
        }
    }

    public void ShowBalloon(
        string title, string body, string? clickAction = null, bool securityAlert = false)
    {
        if (_disposed)
        {
            return;
        }

        if (securityAlert)
        {
            NotificationPreference.DeliverSecurityAlert(() => ShowBalloonNow(title, body, clickAction));
            return;
        }

        NotificationPreference.Deliver(() => ShowBalloonNow(title, body, clickAction));
    }

    private void ShowBalloonNow(string title, string body, string? clickAction)
    {
        if (ToastNotifier.TryShow(title, body, clickAction) != ToastResult.Failed)
        {
            return;
        }

        try
        {
            _balloonClickAction = clickAction;
            _notifyIcon.BalloonTipTitle = title;
            _notifyIcon.BalloonTipText = body;
            _notifyIcon.ShowBalloonTip(5000, title, body, ToolTipIcon.None);
        }
        catch (Exception ex)
        {
            Logging.Log($"TrayController.ShowBalloon failed: {ex}");
        }
    }

    public void SetPulsing(bool pulse)
    {
        if (_disposed)
        {
            return;
        }

        if (pulse)
        {
            if (_pulseTimer is not null)
            {
                return;
            }
            try
            {
                _pulseShowsRed = false;
                var timer = new System.Windows.Forms.Timer { Interval = PulseIntervalMs };
                timer.Tick += (_, _) => OnPulseTick();
                _pulseTimer = timer;
                timer.Start();
                OnPulseTick();
            }
            catch (Exception ex)
            {
                Logging.Log($"TrayController.SetPulsing(start) failed: {ex}");
                StopPulseAndRestore();
            }
        }
        else
        {
            StopPulseAndRestore();
        }
    }

    private void OnPulseTick()
    {
        if (_disposed || _pulseTimer is null)
        {
            return;
        }

        _pulseShowsRed = !_pulseShowsRed;
        var showRed = TrayPulse.ShowsRed(pulseEnabled: true, phaseIsRedTick: _pulseShowsRed);
        SwapIcon(showRed ? _attentionIcon : _normalIcon);
    }

    private void StopPulseAndRestore()
    {
        var timer = _pulseTimer;
        _pulseTimer = null;
        _pulseShowsRed = false;
        if (timer is not null)
        {
            try
            {
                timer.Stop();
                timer.Dispose();
            }
            catch (Exception ex)
            {
                Logging.Log($"TrayController: pulse timer dispose failed: {ex}");
            }
        }

        SwapIcon(_normalIcon);
    }

    private void SwapIcon(Icon icon)
    {
        if (_disposed)
        {
            return;
        }
        try
        {
            _notifyIcon.Icon = icon;
        }
        catch (Exception ex)
        {
            Logging.Log($"TrayController: icon swap failed: {ex}");
        }
    }

    private static Icon LoadTrayIcon()
    {
        try
        {
            var icoPath = Path.Combine(AppContext.BaseDirectory, "assets", "tray-icon.ico");
            if (File.Exists(icoPath))
            {
                return new Icon(icoPath);
            }
        }
        catch (Exception ex)
        {
            Logging.Log($"TrayController: load tray icon failed: {ex}");
        }

        return SystemIcons.Application;
    }

    private static Icon BuildAttentionIcon()
    {
        try
        {
            const int size = 32;
            using var bmp = new Bitmap(size, size);
            using (var g = Graphics.FromImage(bmp))
            {
                g.SmoothingMode = SmoothingMode.AntiAlias;
                g.Clear(Color.Transparent);

                using (var fill = new SolidBrush(Color.FromArgb(255, 0xD7, 0x2D, 0x2D)))
                {
                    g.FillEllipse(fill, 1, 1, size - 2, size - 2);
                }

                using (var mark = new SolidBrush(Color.White))
                {
                    g.FillRectangle(mark, size / 2 - 2, 7, 4, 13);
                    g.FillEllipse(mark, size / 2 - 2, 22, 4, 4);
                }
            }

            var hIcon = bmp.GetHicon();
            try
            {
                using var fromHandle = Icon.FromHandle(hIcon);
                return (Icon)fromHandle.Clone();
            }
            finally
            {
                NativeMethods.DestroyIcon(hIcon);
            }
        }
        catch (Exception ex)
        {
            Logging.Log($"TrayController: build attention icon failed: {ex}");
            return SystemIcons.Error;
        }
    }

    public void Dispose()
    {
        if (_disposed)
        {
            return;
        }

        try
        {
            var timer = _pulseTimer;
            _pulseTimer = null;
            timer?.Stop();
            timer?.Dispose();
        }
        catch (Exception ex)
        {
            Logging.Log($"TrayController.Dispose pulse teardown failed: {ex}");
        }

        _disposed = true;
        try
        {
            _notifyIcon.Visible = false;
            _notifyIcon.ContextMenuStrip?.Dispose();
            _notifyIcon.Dispose();
        }
        catch (Exception ex)
        {
            Logging.Log($"TrayController.Dispose failed: {ex}");
        }

        try { _attentionIcon.Dispose(); } catch { }
        try { _normalIcon.Dispose(); } catch { }
    }

    private static class NativeMethods
    {
        [System.Runtime.InteropServices.DllImport("user32.dll", SetLastError = true)]
        [return: System.Runtime.InteropServices.MarshalAs(
            System.Runtime.InteropServices.UnmanagedType.Bool)]
        public static extern bool DestroyIcon(IntPtr handle);
    }
}
