#nullable enable

using System;
using System.Collections.Generic;
using System.Linq;
using System.Reflection;

using SigmaShake.Desktop.Daemon;

using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class ChildDaemonJobTests
{
    private sealed class FakeJobs
    {
        private int _next = 100;
        public readonly Dictionary<IntPtr, bool> Kill = new();
        public readonly List<(IntPtr Job, int Pid)> Assigned = new();
        public readonly List<bool> CreateArgs = new();
        public readonly List<(IntPtr Job, bool Kill)> LimitCalls = new();

        public IntPtr Create(bool kill)
        {
            CreateArgs.Add(kill);
            var handle = new IntPtr(_next++);
            Kill[handle] = kill;
            return handle;
        }

        public bool Assign(IntPtr job, int pid)
        {
            Assigned.Add((job, pid));
            return true;
        }

        public bool SetLimit(IntPtr job, bool kill)
        {
            LimitCalls.Add((job, kill));
            Kill[job] = kill;
            return true;
        }
    }

    [Fact]
    public void ChildJob_IsCreatedWithKillOnClose_Once_ForAllChildren()
    {
        var jobs = new FakeJobs();
        var childJob = new AlwaysKillJob(jobs.Create, jobs.Assign);

        Assert.True(childJob.Supervise(4001));
        Assert.True(childJob.Supervise(4002));

        Assert.Equal(new[] { true }, jobs.CreateArgs);
        Assert.NotEqual(IntPtr.Zero, childJob.Handle);
        Assert.True(jobs.Kill[childJob.Handle]);
        Assert.Equal(new[] { 4001, 4002 }, jobs.Assigned.Select(a => a.Pid).ToArray());
        Assert.All(jobs.Assigned, a => Assert.Equal(childJob.Handle, a.Job));
    }

    [Fact]
    public void KeepSessionsOn_ClearsTheServeJob_NotTheChildJob()
    {
        var jobs = new FakeJobs();
        var serveJob = jobs.Create(true);
        var childJob = new AlwaysKillJob(jobs.Create, jobs.Assign);
        Assert.True(childJob.Supervise(4001));
        Assert.NotEqual(serveJob, childJob.Handle);

        var manager = new DaemonManager
        {
            KeepSessionsActive = () => true,
            SetJobKillOnClose = kill => jobs.SetLimit(serveJob, kill),
        };
        Assert.True(manager.ApplyKeepSessions());
        manager.Detach();

        Assert.False(jobs.Kill[serveJob]);
        Assert.True(jobs.Kill[childJob.Handle]);
        Assert.NotEmpty(jobs.LimitCalls);
        Assert.All(jobs.LimitCalls, c => Assert.Equal(serveJob, c.Job));
    }

    [Fact]
    public void ChildJob_HasNoWayToClearTheLimit()
    {
        const BindingFlags all = BindingFlags.Instance | BindingFlags.Static | BindingFlags.Public | BindingFlags.NonPublic
            | BindingFlags.DeclaredOnly;
        var methods = typeof(AlwaysKillJob).GetMethods(all).Select(m => m.Name).OrderBy(n => n, StringComparer.Ordinal).ToArray();

        Assert.Equal(new[] { "Ensure", "Supervise", "get_Handle" }, methods);
        Assert.DoesNotContain(typeof(AlwaysKillJob).GetFields(all),
            f => f.FieldType == typeof(Func<IntPtr, bool, bool>));
    }

    [Fact]
    public void ChildJob_FailedCreate_GivesFalse_AndTriesOnce()
    {
        var calls = 0;
        var childJob = new AlwaysKillJob(_ => { calls++; return IntPtr.Zero; }, (_, _) => true);

        Assert.False(childJob.Supervise(4001));
        Assert.False(childJob.Supervise(4002));

        Assert.Equal(1, calls);
        Assert.Equal(IntPtr.Zero, childJob.Handle);
    }

    [Fact]
    public void ChildJob_FailedAssign_ThrowingAssign_AndNullPid_AreHandled()
    {
        var jobs = new FakeJobs();
        var refuse = new AlwaysKillJob(jobs.Create, (_, _) => false);
        Assert.False(refuse.Supervise(4001));

        var boom = new AlwaysKillJob(jobs.Create, (_, _) => throw new InvalidOperationException("x"));
        Assert.False(boom.Supervise(4001));

        var none = new AlwaysKillJob(jobs.Create, jobs.Assign);
        Assert.True(none.Supervise(null));
        Assert.Equal(IntPtr.Zero, none.Handle);
    }

    [Fact]
    public void ChildJob_ThrowingCreate_GivesFalse()
    {
        var childJob = new AlwaysKillJob(_ => throw new DllNotFoundException("kernel32"), (_, _) => true);

        Assert.False(childJob.Supervise(4001));
        Assert.Equal(IntPtr.Zero, childJob.Handle);
    }

    [Fact]
    public void ProductionWiring_ChildrenUseTheChildJob_ServeUsesTheServeJob()
    {
        var supervise = new ChildDaemonSupervisor().Supervise.Method;
        Assert.Equal(typeof(JobObject), supervise.DeclaringType);
        Assert.Equal(nameof(JobObject.SuperviseChildDaemon), supervise.Name);

        var serve = new DaemonManager().SuperviseChild.Method;
        Assert.Equal(nameof(JobObject.SuperviseChild), serve.Name);
        Assert.NotEqual(supervise.Name, serve.Name);
    }

    [Fact]
    public void ChildDaemonSupervisor_NeverTouchesTheServeJobLimit()
    {
        const BindingFlags all = BindingFlags.Instance | BindingFlags.Static | BindingFlags.Public | BindingFlags.NonPublic;
        var names = typeof(ChildDaemonSupervisor).GetMembers(all).Select(m => m.Name);

        Assert.DoesNotContain(names, n => n.Contains("KillOnClose", StringComparison.Ordinal));
        Assert.DoesNotContain(names, n => n.Contains("SetLimit", StringComparison.Ordinal));
    }
}
