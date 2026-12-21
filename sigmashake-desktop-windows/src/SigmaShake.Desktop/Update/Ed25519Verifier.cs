using System;
using System.Numerics;
using System.Security.Cryptography;

namespace SigmaShake.Desktop.Update;

internal static class Ed25519Verifier
{
    private static readonly BigInteger P = (BigInteger.One << 255) - 19;

    private static readonly BigInteger L =
        (BigInteger.One << 252) + BigInteger.Parse("27742317777372353535851937790883648493");

    private static readonly BigInteger D = Mod(-121665 * Inv(121666));

    private static readonly BigInteger SqrtM1 = BigInteger.ModPow(2, (P - 1) / 4, P);

    private static readonly Point BasePoint = MakeBasePoint();

    private readonly record struct Point(BigInteger X, BigInteger Y, BigInteger Z, BigInteger T);

    public static bool Verify(
        ReadOnlySpan<byte> publicKey, ReadOnlySpan<byte> message, ReadOnlySpan<byte> signature)
    {
        try
        {
            if (publicKey.Length != 32 || signature.Length != 64) return false;
            if (!TryDecode(publicKey, out var a)) return false;

            var rEncoded = signature.Slice(0, 32);
            if (!TryDecode(rEncoded, out var r)) return false;

            var s = new BigInteger(signature.Slice(32, 32), isUnsigned: true, isBigEndian: false);
            if (s >= L) return false;

            var hashInput = new byte[64 + message.Length];
            rEncoded.CopyTo(hashInput);
            publicKey.CopyTo(hashInput.AsSpan(32));
            message.CopyTo(hashInput.AsSpan(64));
            var digest = SHA512.HashData(hashInput);
            var k = new BigInteger(digest, isUnsigned: true, isBigEndian: false) % L;

            var sB = Multiply(s, BasePoint);
            var kA = Multiply(k, a);
            return PointEqual(sB, Add(r, kA));
        }
        catch
        {
            return false;
        }
    }

    private static BigInteger Mod(BigInteger a)
    {
        var r = a % P;
        return r.Sign < 0 ? r + P : r;
    }

    private static BigInteger Inv(BigInteger a) => BigInteger.ModPow(Mod(a), P - 2, P);

    private static Point Add(Point p, Point q)
    {
        var a = Mod((p.Y - p.X) * (q.Y - q.X));
        var b = Mod((p.Y + p.X) * (q.Y + q.X));
        var c = Mod(p.T * 2 * D * q.T);
        var d = Mod(p.Z * 2 * q.Z);
        var e = b - a;
        var f = d - c;
        var g = d + c;
        var h = b + a;
        return new Point(Mod(e * f), Mod(g * h), Mod(f * g), Mod(e * h));
    }

    private static Point Multiply(BigInteger scalar, Point point)
    {
        var result = new Point(BigInteger.Zero, BigInteger.One, BigInteger.One, BigInteger.Zero);
        var addend = point;
        while (!scalar.IsZero)
        {
            if (!scalar.IsEven) result = Add(result, addend);
            addend = Add(addend, addend);
            scalar >>= 1;
        }
        return result;
    }

    private static bool PointEqual(Point p, Point q)
    {
        if (!Mod(p.X * q.Z - q.X * p.Z).IsZero) return false;
        if (!Mod(p.Y * q.Z - q.Y * p.Z).IsZero) return false;
        return true;
    }

    private static bool TryDecode(ReadOnlySpan<byte> encoded, out Point point)
    {
        point = default;
        if (encoded.Length != 32) return false;

        var y = new BigInteger(encoded, isUnsigned: true, isBigEndian: false);
        var signBit = !(y >> 255).IsZero;
        y &= (BigInteger.One << 255) - 1;
        if (y >= P) return false;

        var y2 = Mod(y * y);
        var x2 = Mod((y2 - 1) * Inv(D * y2 + 1));

        BigInteger x;
        if (x2.IsZero)
        {
            if (signBit) return false;
            x = BigInteger.Zero;
        }
        else
        {
            x = BigInteger.ModPow(x2, (P + 3) / 8, P);
            if (!Mod(x * x - x2).IsZero) x = Mod(x * SqrtM1);
            if (!Mod(x * x - x2).IsZero) return false;
            if ((!x.IsEven) != signBit) x = P - x;
        }

        point = new Point(x, y, BigInteger.One, Mod(x * y));
        return true;
    }

    private static Point MakeBasePoint()
    {
        var y = Mod(4 * Inv(5));
        var encoded = new byte[32];
        if (!y.TryWriteBytes(encoded, out _, isUnsigned: true, isBigEndian: false))
            throw new InvalidOperationException("Ed25519 base point encoding failed");
        if (!TryDecode(encoded, out var b))
            throw new InvalidOperationException("Ed25519 base point decode failed");
        return b;
    }
}
