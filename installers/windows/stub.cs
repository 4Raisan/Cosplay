using System;
using System.Diagnostics;
using System.IO;
using System.IO.Compression;
using System.Reflection;
using System.Text;

class Program
{
    static bool HasFlag(string[] args, string flag)
    {
        foreach (string a in args)
        {
            if (string.Equals(a, flag, StringComparison.OrdinalIgnoreCase)) return true;
        }
        return false;
    }

    static void Fail(string msg, bool silent)
    {
        Console.Error.WriteLine(msg);
        if (!silent)
        {
            Console.WriteLine("Press any key to exit...");
            try { Console.ReadKey(); } catch { }
        }
        Environment.Exit(1);
    }

    static void StopRunningCosplay()
    {
        try
        {
            foreach (Process p in Process.GetProcessesByName("cosplay"))
            {
                try
                {
                    p.Kill();
                    p.WaitForExit(3000);
                }
                catch { }
            }
        }
        catch { }
    }

    static void Main(string[] args)
    {
        bool silent = HasFlag(args, "--silent") || HasFlag(args, "-Silent");
        bool noLaunch = HasFlag(args, "--no-launch") || HasFlag(args, "-NoLaunch");
        bool noShortcuts = HasFlag(args, "--no-shortcuts") || HasFlag(args, "-NoShortcuts");

        string self = Assembly.GetExecutingAssembly().Location;
        byte[] data;
        try { data = File.ReadAllBytes(self); }
        catch (Exception ex) { Fail("Cannot read installer: " + ex.Message, silent); return; }

        const string magic = "COSPLAYSFX";
        int n = data.Length;
        if (n < magic.Length + 8 || Encoding.ASCII.GetString(data, n - magic.Length - 8, magic.Length) != magic)
            Fail("Corrupt installer package (missing payload).", silent);

        long zipLen = BitConverter.ToInt64(data, n - 8);
        long zipStartLong = (long)n - magic.Length - 8 - zipLen;
        if (zipStartLong < 0 || zipLen <= 0 || zipLen > data.Length)
            Fail("Corrupt installer package (invalid payload length).", silent);

        int zipStart = (int)zipStartLong;
        string tmp = Path.Combine(Path.GetTempPath(), "cosplay-setup-" + Guid.NewGuid().ToString("N") + ".zip");
        try
        {
            using (FileStream fs = File.Create(tmp))
            {
                fs.Write(data, zipStart, (int)zipLen);
            }
        }
        catch (Exception ex) { Fail("Cannot write temp package: " + ex.Message, silent); return; }

        string dest = Environment.GetEnvironmentVariable("COSPLAY_INSTALL_DIR");
        if (string.IsNullOrEmpty(dest))
        {
            dest = Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData), "Cosplay");
        }

        StopRunningCosplay();

        try
        {
            if (Directory.Exists(dest)) Directory.Delete(dest, true);
            Directory.CreateDirectory(dest);
            ZipFile.ExtractToDirectory(tmp, dest);
        }
        catch (Exception ex) { Fail("Extract failed: " + ex.Message, silent); return; }
        finally { try { File.Delete(tmp); } catch { } }

        string ps = Path.Combine(dest, "install.ps1");
        if (!File.Exists(ps)) Fail("install.ps1 missing after extraction.", silent);

        StringBuilder psArgs = new StringBuilder();
        psArgs.Append("-NoProfile -ExecutionPolicy Bypass -File \"").Append(ps).Append("\"");
        psArgs.Append(" -InstallDir \"").Append(dest).Append("\"");
        if (silent) psArgs.Append(" -Silent");
        if (noLaunch) psArgs.Append(" -NoLaunch");
        if (noShortcuts) psArgs.Append(" -NoShortcuts");

        try
        {
            ProcessStartInfo psi = new ProcessStartInfo("powershell.exe", psArgs.ToString());
            psi.UseShellExecute = false;
            Process p = Process.Start(psi);
            p.WaitForExit();
            Environment.Exit(p.ExitCode);
        }
        catch (Exception ex) { Fail("Cannot launch installer script: " + ex.Message, silent); }
    }
}
