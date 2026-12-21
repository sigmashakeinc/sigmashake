namespace SigmaShake.Desktop.Core;

public enum PeSubsystemKind
{
    Unknown = 0,

    Gui = 2,

    Console = 3,
}

public static class PeSubsystem
{
    private const int PE32Magic = 0x10b;
    private const int PE32PlusMagic = 0x20b;

    private const int SubsystemOffsetInOptionalHeader = 68;

    public static PeSubsystemKind Read(string path)
    {
        try
        {
            byte[] head;
            using (FileStream fs = File.OpenRead(path))
            {
                int cap = (int)Math.Min(fs.Length, 4096);
                head = new byte[cap];
                int total = 0;
                while (total < cap)
                {
                    int n = fs.Read(head, total, cap - total);
                    if (n == 0) break;
                    total += n;
                }
                if (total < cap) Array.Resize(ref head, total);
            }
            return Read(head);
        }
        catch
        {
            return PeSubsystemKind.Unknown;
        }
    }

    public static PeSubsystemKind Read(byte[] bytes)
    {
        if (bytes is null || bytes.Length < 0x40) return PeSubsystemKind.Unknown;

        if (bytes[0] != 0x4d || bytes[1] != 0x5a) return PeSubsystemKind.Unknown;

        uint peOffsetU = ReadU32(bytes, 0x3C);
        if (peOffsetU > int.MaxValue) return PeSubsystemKind.Unknown;
        int peOffset = (int)peOffsetU;
        if (peOffset < 0) return PeSubsystemKind.Unknown;

        long optionalHeaderOffsetL = (long)peOffset + 4 + 20;
        long subsystemOffsetL = optionalHeaderOffsetL + SubsystemOffsetInOptionalHeader;
        if (subsystemOffsetL + 2 > bytes.Length) return PeSubsystemKind.Unknown;

        int optionalHeaderOffset = (int)optionalHeaderOffsetL;
        int subsystemOffset = (int)subsystemOffsetL;

        if (bytes[peOffset] != 0x50 || bytes[peOffset + 1] != 0x45
            || bytes[peOffset + 2] != 0x00 || bytes[peOffset + 3] != 0x00)
        {
            return PeSubsystemKind.Unknown;
        }

        int magic = ReadU16(bytes, optionalHeaderOffset);
        if (magic != PE32Magic && magic != PE32PlusMagic) return PeSubsystemKind.Unknown;

        int subsystem = ReadU16(bytes, subsystemOffset);
        return subsystem switch
        {
            (int)PeSubsystemKind.Gui => PeSubsystemKind.Gui,
            (int)PeSubsystemKind.Console => PeSubsystemKind.Console,
            _ => PeSubsystemKind.Unknown,
        };
    }

    private const int CertDirectoryIndex = 4;
    private const int Pe32NumberOfRvaAndSizesOffset = 92;
    private const int Pe32DataDirectoryOffset = 96;
    private const int Pe32PlusNumberOfRvaAndSizesOffset = 108;
    private const int Pe32PlusDataDirectoryOffset = 112;

    public static bool HasCertificateTable(string path)
    {
        try
        {
            byte[] head;
            using (FileStream fs = File.OpenRead(path))
            {
                int cap = (int)Math.Min(fs.Length, 4096);
                head = new byte[cap];
                int total = 0;
                while (total < cap)
                {
                    int n = fs.Read(head, total, cap - total);
                    if (n == 0) break;
                    total += n;
                }
                if (total < cap) Array.Resize(ref head, total);
            }
            return HasCertificateTable(head);
        }
        catch
        {
            return false;
        }
    }

    public static bool HasCertificateTable(byte[] bytes)
    {
        if (bytes is null || bytes.Length < 0x40) return false;
        if (bytes[0] != 0x4d || bytes[1] != 0x5a) return false;

        uint peOffsetU = ReadU32(bytes, 0x3C);
        if (peOffsetU > int.MaxValue) return false;
        int peOffset = (int)peOffsetU;
        if (peOffset < 0) return false;

        long optionalHeaderOffsetL = (long)peOffset + 4 + 20;
        if (optionalHeaderOffsetL + 2 > bytes.Length) return false;
        if (bytes[peOffset] != 0x50 || bytes[peOffset + 1] != 0x45
            || bytes[peOffset + 2] != 0x00 || bytes[peOffset + 3] != 0x00)
        {
            return false;
        }

        int magic = ReadU16(bytes, (int)optionalHeaderOffsetL);
        int nRvaOffInOptional;
        int dataDirOffInOptional;
        if (magic == PE32Magic)
        {
            nRvaOffInOptional = Pe32NumberOfRvaAndSizesOffset;
            dataDirOffInOptional = Pe32DataDirectoryOffset;
        }
        else if (magic == PE32PlusMagic)
        {
            nRvaOffInOptional = Pe32PlusNumberOfRvaAndSizesOffset;
            dataDirOffInOptional = Pe32PlusDataDirectoryOffset;
        }
        else
        {
            return false;
        }

        long nRvaOff = optionalHeaderOffsetL + nRvaOffInOptional;
        if (nRvaOff + 4 > bytes.Length) return false;
        uint nRva = ReadU32(bytes, (int)nRvaOff);
        if (nRva < CertDirectoryIndex + 1) return false;

        long certDirOff = optionalHeaderOffsetL + dataDirOffInOptional + (CertDirectoryIndex * 8);
        if (certDirOff + 8 > bytes.Length) return false;
        uint fileOffset = ReadU32(bytes, (int)certDirOff);
        uint size = ReadU32(bytes, (int)certDirOff + 4);
        return fileOffset > 0 && size > 0;
    }

    private static ushort ReadU16(byte[] b, int off) =>
        (ushort)(b[off] | (b[off + 1] << 8));

    private static uint ReadU32(byte[] b, int off) =>
        (uint)(b[off] | (b[off + 1] << 8) | (b[off + 2] << 16) | (b[off + 3] << 24));
}
