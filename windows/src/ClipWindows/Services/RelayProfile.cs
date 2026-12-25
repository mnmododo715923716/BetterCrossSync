using System;
using System.Linq;
using System.Security.Cryptography;
using System.Text;

namespace ClipWindows.Services;

/// <summary>Only the device-scoped credential is saved, protected with Windows DPAPI.</summary>
public sealed record RelayProfile(string Host, int Port, string Fingerprint, string DeviceId, string ProtectedToken)
{
    public static RelayProfile Create(string host, string port, string fingerprint, string key, string deviceId)
    {
        host = host.Trim();
        if (Uri.CheckHostName(host) == UriHostNameType.Unknown)
            throw new ArgumentException("Enter a host name or IP address without a scheme or port.");
        if (!int.TryParse(port, out int portNumber) || portNumber is < 1 or > 65535)
            throw new ArgumentException("Enter a port between 1 and 65535.");
        fingerprint = string.Concat(fingerprint.Where(c => !char.IsWhiteSpace(c) && c != ':')).ToLowerInvariant();
        if (fingerprint.Length != 64 || !fingerprint.All(Uri.IsHexDigit))
            throw new ArgumentException("Use the full 64-digit SHA-256 fingerprint from your relay.");
        key = key.Trim();
        if (key.Length != 64 || !key.All(Uri.IsHexDigit))
            throw new ArgumentException("Enter the 64 hexadecimal digits of the login key from .env.");
        if (key.Equals(fingerprint, StringComparison.OrdinalIgnoreCase))
            throw new ArgumentException("The server certificate fingerprint and the login key must be different.");
        if (!Guid.TryParseExact(deviceId, "D", out _))
            throw new ArgumentException("Invalid device ID.");

        byte[] secret = Convert.FromHexString(key);
        byte[] context = Context(fingerprint, deviceId);
        try
        {
            byte[] token = HMACSHA256.HashData(secret, context);
            try
            {
                var encrypted = ProtectedData.Protect(token, context, DataProtectionScope.CurrentUser);
                return new RelayProfile(host, portNumber, fingerprint, deviceId, Convert.ToBase64String(encrypted));
            }
            finally { CryptographicOperations.ZeroMemory(token); }
        }
        finally { CryptographicOperations.ZeroMemory(secret); }
    }

    private static byte[] Context(string fingerprint, string deviceId) =>
        Encoding.UTF8.GetBytes($"CrossSync-v2:{fingerprint}:{deviceId}");

    internal string UnprotectToken()
    {
        var token = ProtectedData.Unprotect(Convert.FromBase64String(ProtectedToken),
            Context(Fingerprint, DeviceId), DataProtectionScope.CurrentUser);
        try { return Convert.ToHexStringLower(token); }
        finally { CryptographicOperations.ZeroMemory(token); }
    }
}
