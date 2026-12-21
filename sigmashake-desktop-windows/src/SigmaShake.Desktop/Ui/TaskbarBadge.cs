using System.Diagnostics.CodeAnalysis;
using System.Drawing.Drawing2D;
using System.Drawing.Text;
using System.Globalization;
using System.Runtime.InteropServices;
using SigmaShake.Desktop.Core;

namespace SigmaShake.Desktop.Ui;

internal interface ITaskbarOverlay
{
    void Set(IntPtr hwnd, IntPtr icon, string description);
}

internal static class TaskbarBadge
{
    internal const int MaxDigit = 9;

    private const int IconSize = 16;

    internal static ITaskbarOverlay Overlay { get; set; } = new ComTaskbarOverlay();

    internal static string Text(int count) =>
        count > MaxDigit ? "9+" : Math.Max(count, 0).ToString(CultureInfo.InvariantCulture);

    internal static string Description(int count) =>
        count == 1 ? "1 pending approval" : $"{count} pending approvals";

    internal static bool Apply(IntPtr hwnd, int count)
    {
        if (hwnd == IntPtr.Zero)
        {
            return false;
        }

        try
        {
            if (count <= 0)
            {
                Overlay.Set(hwnd, IntPtr.Zero, "");
                return true;
            }

            using var icon = BuildIcon(count);
            Overlay.Set(hwnd, icon.Handle, Description(count));
            return true;
        }
        catch (Exception ex)
        {
            Logging.Log($"TaskbarBadge: overlay failed: {ex.GetType().Name}: {ex.Message}");
            return false;
        }
    }

    internal static Icon BuildIcon(int count)
    {
        using var bmp = new Bitmap(IconSize, IconSize);
        using (var g = Graphics.FromImage(bmp))
        {
            g.SmoothingMode = SmoothingMode.AntiAlias;
            g.TextRenderingHint = TextRenderingHint.AntiAliasGridFit;
            g.Clear(Color.Transparent);
            using (var fill = new SolidBrush(Color.FromArgb(255, 0xD7, 0x2D, 0x2D)))
            {
                g.FillEllipse(fill, 0, 0, IconSize - 1, IconSize - 1);
            }

            var text = Text(count);
            using var font = new Font("Segoe UI", text.Length > 1 ? 6.5f : 8f, FontStyle.Bold, GraphicsUnit.Point);
            using var white = new SolidBrush(Color.White);
            using var format = new StringFormat
            {
                Alignment = StringAlignment.Center,
                LineAlignment = StringAlignment.Center,
            };
            g.DrawString(text, font, white, new RectangleF(0, 0, IconSize, IconSize), format);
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

    private static class NativeMethods
    {
        [DllImport("user32.dll", SetLastError = true)]
        [return: MarshalAs(UnmanagedType.Bool)]
        public static extern bool DestroyIcon(IntPtr handle);
    }
}

[ComImport]
[Guid("ea1afb91-9e28-4b86-90e9-9e9f8a5eefaf")]
[InterfaceType(ComInterfaceType.InterfaceIsIUnknown)]
internal interface ITaskbarList3
{
    [PreserveSig] int HrInit();
    [PreserveSig] int AddTab(IntPtr hwnd);
    [PreserveSig] int DeleteTab(IntPtr hwnd);
    [PreserveSig] int ActivateTab(IntPtr hwnd);
    [PreserveSig] int SetActiveAlt(IntPtr hwnd);

    [PreserveSig] int MarkFullscreenWindow(IntPtr hwnd, [MarshalAs(UnmanagedType.Bool)] bool fullscreen);

    [PreserveSig] int SetProgressValue(IntPtr hwnd, ulong completed, ulong total);
    [PreserveSig] int SetProgressState(IntPtr hwnd, int flags);
    [PreserveSig] int RegisterTab(IntPtr hwndTab, IntPtr hwndMdi);
    [PreserveSig] int UnregisterTab(IntPtr hwndTab);
    [PreserveSig] int SetTabOrder(IntPtr hwndTab, IntPtr hwndInsertBefore);
    [PreserveSig] int SetTabActive(IntPtr hwndTab, IntPtr hwndMdi, uint reserved);
    [PreserveSig] int ThumbBarAddButtons(IntPtr hwnd, uint count, IntPtr buttons);
    [PreserveSig] int ThumbBarUpdateButtons(IntPtr hwnd, uint count, IntPtr buttons);
    [PreserveSig] int ThumbBarSetImageList(IntPtr hwnd, IntPtr imageList);
    [PreserveSig] int SetOverlayIcon(IntPtr hwnd, IntPtr icon, [MarshalAs(UnmanagedType.LPWStr)] string? description);
    [PreserveSig] int SetThumbnailTooltip(IntPtr hwnd, [MarshalAs(UnmanagedType.LPWStr)] string tip);
    [PreserveSig] int SetThumbnailClip(IntPtr hwnd, IntPtr clip);
}

[ExcludeFromCodeCoverage]
internal sealed class ComTaskbarOverlay : ITaskbarOverlay
{
    private static readonly Guid ClassId = new("56FDF344-FD6D-11d0-958A-006097C9A090");

    private ITaskbarList3? _list;

    public void Set(IntPtr hwnd, IntPtr icon, string description)
    {
        var list = _list ??= Create();
        var hr = list.SetOverlayIcon(hwnd, icon, icon == IntPtr.Zero ? null : description);
        if (hr < 0)
        {
            Marshal.ThrowExceptionForHR(hr);
        }
    }

    private static ITaskbarList3 Create()
    {
        var type = Type.GetTypeFromCLSID(ClassId)
            ?? throw new InvalidOperationException("the taskbar list class is not registered");
        var list = (ITaskbarList3)Activator.CreateInstance(type)!;
        var hr = list.HrInit();
        if (hr < 0)
        {
            Marshal.ThrowExceptionForHR(hr);
        }

        return list;
    }
}
