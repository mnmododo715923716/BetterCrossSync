using System;
using System.Collections.Generic;
using System.IO;
using System.Linq;
using System.Net.Security;
using System.Net.Sockets;
using System.Security.Authentication;
using System.Security.Cryptography;
using System.Security.Cryptography.X509Certificates;
using System.Text.Json;
using System.Threading;
using System.Threading.Tasks;
using ClipWindows.Models;
using ClipWindows.Protocol;
using ClipWindows.Services;

namespace ClipWindows.Network;

public partial class NetworkServerService
{
    // The relay is a single physical connection. DEVICE_LIST contains its logical destinations.
    private readonly object _relayLock = new();
    private volatile ClientConnection? _relayConnection;
    private volatile IReadOnlyList<DevicePeer> _relayPeers = [];
    public bool IsRelayOnline => _relayConnection is { Closed: false };
    private sealed record RelayReply(bool Accepted, int Version, bool Relay, string? Reason);
    public event Action<string, IReadOnlyList<DevicePeer>, CancellationToken>? RelayStateChanged;

    private ClientConnection? FindConnection(string deviceId)
    {
        if (_settings.Relay == null) return _clients.GetValueOrDefault(deviceId);
        lock (_relayLock)
            return _relayPeers.Any(p => p.DeviceId == deviceId) ? _relayConnection : null;
    }

    private void HandleRelayPeers(ClientConnection conn, byte[] payload, CancellationToken ct)
    {
        var list = JsonSerializer.Deserialize<DeviceListEntry[]>(payload, JsonOptions)
            ?? throw new InvalidDataException("Expected a device list.");
        if (list.Any(d => d == null || !Guid.TryParseExact(d.Id, "D", out _) || string.IsNullOrWhiteSpace(d.Name)))
            throw new InvalidDataException("Invalid device list.");

        var peers = list.DistinctBy(d => d.Id).Select(d => new DevicePeer
        {
            DeviceId = d.Id, DeviceName = d.Name, IpAddress = "relay", IsConnected = true
        }).ToList();
        lock (_relayLock)
        {
            if (ct.IsCancellationRequested || _relayConnection != conn) return;
            _relayPeers = peers;
        }
        string status = peers.Count == 0 ? "Waiting for another device" : $"{peers.Count} online";
        RelayStateChanged?.Invoke($"TLS connected to {conn.Peer.IpAddress} · {status}", peers, ct);
    }

    private async Task RunRelayLoopAsync(RelayProfile profile, CancellationToken ct)
    {
        void Status(string message) => RelayStateChanged?.Invoke(message, [], ct);
        int backoff = 2;
        while (!ct.IsCancellationRequested)
        {
            try
            {
                Status($"Connecting to {profile.Host}:{profile.Port}…");
                using var client = new TcpClient { NoDelay = true };
                using var timeout = CancellationTokenSource.CreateLinkedTokenSource(ct);
                timeout.CancelAfter(HandshakeTimeoutMs);
                await client.ConnectAsync(profile.Host, profile.Port, timeout.Token);
                using var ssl = new SslStream(client.GetStream());
                await LoginAsync(ssl, profile, timeout.Token);
                timeout.CancelAfter(Timeout.Infinite);

                var peer = new DevicePeer
                {
                    DeviceId = "relay", DeviceName = "CrossSync Relay", IpAddress = profile.Host,
                    Port = profile.Port, IsConnected = true
                };
                var conn = new ClientConnection(client, ssl, peer, isRelay: true);
                lock (_relayLock)
                {
                    if (ct.IsCancellationRequested) return;
                    _relayConnection = conn;
                }
                try
                {
                    backoff = 2;
                    Status($"TLS connected to {profile.Host} · Waiting for the device list");
                    await HandleClientCommunicationAsync(conn, ct);
                }
                finally
                {
                    conn.Close();
                    lock (_relayLock)
                    {
                        if (_relayConnection == conn)
                        {
                            _relayConnection = null;
                            _relayPeers = [];
                        }
                    }
                }
            }
            catch (OperationCanceledException) when (ct.IsCancellationRequested) { return; }
            catch (RelayLoginException ex)
            {
                Status(ex.Message);
                return;
            }
            catch (AuthenticationException)
            {
                Status("TLS verification failed. Check the relay fingerprint and certificate dates.");
                return;
            }
            catch (Exception ex) when (ex is FormatException or CryptographicException or ArgumentException)
            {
                Status("Cannot use the saved relay credentials. Sign in again.");
                return;
            }
            catch (Exception ex) when (ex is IOException or SocketException or OperationCanceledException
                                       or InvalidDataException or JsonException or ObjectDisposedException)
            {
                // A transient disconnect or timeout. Never fall back to unencrypted TCP or LAN.
            }

            if (ct.IsCancellationRequested) return;
            Status($"Relay unavailable. Retrying in {backoff}s…");
            try { await Task.Delay(TimeSpan.FromSeconds(backoff), ct); }
            catch (OperationCanceledException) { return; }
            backoff = Math.Min(30, backoff * 2);
        }
    }

    private sealed class RelayLoginException(string message) : Exception(message);

    private static async Task LoginAsync(SslStream stream, RelayProfile profile, CancellationToken ct)
    {
        var pin = Convert.FromHexString(profile.Fingerprint);
        // The full, out-of-band leaf pin is the trust anchor, including for self-signed relays.
        await stream.AuthenticateAsClientAsync(new SslClientAuthenticationOptions
        {
            TargetHost = profile.Host,
            EnabledSslProtocols = SslProtocols.Tls12 | SslProtocols.Tls13,
            AllowTlsResume = false,
            RemoteCertificateValidationCallback = (_, certificate, _, _) =>
                certificate is X509Certificate2 leaf && leaf.NotBefore <= DateTime.Now && DateTime.Now <= leaf.NotAfter &&
                CryptographicOperations.FixedTimeEquals(pin, leaf.GetCertHash(HashAlgorithmName.SHA256))
        }, ct);

        var request = new HandshakeRequest(Environment.MachineName, profile.DeviceId, profile.UnprotectToken(),
            null, ProtocolConstants.ProtocolVersion);
        byte[] frame = PacketHeader.BuildFrame(MessageType.Handshake, ProtocolFlags.None,
            JsonSerializer.SerializeToUtf8Bytes(request, JsonOptions));
        await stream.WriteAsync(frame, ct);
        var header = await PacketHeader.ReadFromAsync(stream, ct);
        if (header.Type != MessageType.Handshake || header.PayloadLength is <= 0 or > ProtocolConstants.MaxControlPayloadBytes)
            throw new InvalidDataException("Invalid relay handshake.");
        byte[] payload = new byte[header.PayloadLength];
        await stream.ReadExactlyAsync(payload, ct);
        var reply = JsonSerializer.Deserialize<RelayReply>(payload, JsonOptions);
        if (reply is not { Accepted: true, Relay: true, Version: ProtocolConstants.ProtocolVersion })
        {
            if (reply?.Reason == "server_full") throw new IOException("Relay full.");
            if (reply?.Reason == "invalid_token")
                throw new RelayLoginException("Login rejected. Check CROSSSYNC_LOGIN_KEY and sign in again.");
            throw new RelayLoginException("This server is not a compatible CrossSync relay.");
        }
    }
}
