using Ssfw;

namespace SigmaShake.Desktop.Ui;

public sealed record AppMenuEntry(string Label, string? Action)
{
    public bool IsSeparator => Action is null;
}

public sealed record AppMenuGroup(string Title, IReadOnlyList<AppMenuEntry> Entries);

public static class AppMenu
{
    private static AppMenuEntry Item(string label, SsfwAction action) => new(label, SsfwWire.Id(action));

    private static readonly AppMenuEntry Separator = new("", null);

    public static IReadOnlyList<AppMenuGroup> Build(bool devtoolsAllowed)
    {
        var view = new List<AppMenuEntry> { Item("Reload Dashboard", SsfwAction.Reload) };
        if (devtoolsAllowed)
        {
            view.Add(Separator);
            view.Add(Item("Toggle Developer Tools", SsfwAction.ToggleDevtools));
        }

        return new[]
        {
            new AppMenuGroup("SigmaShake Desktop", new[]
            {
                Item("About SigmaShake Desktop", SsfwAction.About),
                Separator,
                Item("Quit", SsfwAction.Quit),
            }),
            new AppMenuGroup("File", new[]
            {
                Item("New Window", SsfwAction.NewWindow),
                Item("Close Window", SsfwAction.CloseWindow),
            }),
            new AppMenuGroup("View", view),
            new AppMenuGroup("Window", new[]
            {
                Item("Minimize", SsfwAction.Minimize),
                Item("Zoom", SsfwAction.Zoom),
            }),
            new AppMenuGroup("Help", new[]
            {
                Item("SigmaShake Help", SsfwAction.Docs),
                Item("Privacy Policy", SsfwAction.Privacy),
            }),
        };
    }

    public static FormWindowState Zoomed(FormWindowState current) =>
        current == FormWindowState.Maximized ? FormWindowState.Normal : FormWindowState.Maximized;

    public static MenuStrip Create(IReadOnlyList<AppMenuGroup> groups, Action<string?> dispatch)
    {
        var strip = new MenuStrip { Dock = DockStyle.Top };
        foreach (var group in groups)
        {
            var top = new ToolStripMenuItem(group.Title);
            foreach (var entry in group.Entries)
            {
                if (entry.IsSeparator)
                {
                    top.DropDownItems.Add(new ToolStripSeparator());
                    continue;
                }

                var item = new ToolStripMenuItem(entry.Label) { Tag = entry.Action };
                var action = entry.Action;
                item.Click += (_, _) => dispatch(action);
                top.DropDownItems.Add(item);
            }

            strip.Items.Add(top);
        }

        return strip;
    }
}
