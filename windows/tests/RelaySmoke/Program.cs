// dotnet run --project windows/tests/RelaySmoke
// Optional: pass a loopback test relay port and certificate SHA-256, with CROSSSYNC_LOGIN_KEY
// in the environment. Use a dedicated empty relay. No WPF window, registry, or clipboard access.
using System.Net;
using System.Net.Security;
using System.Net.Sockets;
using System.Security.Cryptography;
using System.Text;
using System.Text.Json;
using ClipWindows.Models;
using ClipWindows.Network;
using ClipWindows.Protocol;
using ClipWindows.Services;

using var deadline = new CancellationTokenSource(TimeSpan.FromSeconds(45));
var ct = deadline.Token;
var temp = Directory.CreateDirectory(Path.Combine(AppContext.BaseDirectory, $"smoke-{Guid.NewGuid():N}"));
try
{
    if (args.Length == 0)
    {
        await FixtureTest();
        Console.WriteLine("PASS pinned TLS, token, DPAPI round trip, heartbeat, reconnect");
    }
    else if (args.Length == 2)
    {
        await IntegrationTest(args[0], args[1], Environment.GetEnvironmentVariable("CROSSSYNC_LOGIN_KEY")
            ?? throw new ArgumentException("Missing test login key."));
        Console.WriteLine("PASS pin and key rejection, device list, clipboard text and image, directed multi-chunk file");
    }
    else throw new ArgumentException("Expected no arguments or <loopback-port> <SHA256>.");
}
finally
{
    temp.Delete(recursive: true);
}

void Check(bool condition, string message)
{
    if (!condition) throw new InvalidDataException(message);
}

NetworkServerService Client(string port, string pin, string key, string id)
{
    var profile = RelayProfile.Create("127.0.0.1", port, pin, key, id);
    string json = JsonSerializer.Serialize(profile);
    Check(!json.Contains(key, StringComparison.OrdinalIgnoreCase), "Key in settings.");
    return new NetworkServerService(new AppSettings
    {
        RelayDeviceId = id,
        Relay = JsonSerializer.Deserialize<RelayProfile>(json) ?? throw new InvalidDataException(),
        DownloadDirectory = Path.Combine(temp.FullName, id)
    });
}

async Task FixtureTest()
{
    using var certificate = CertificateManager.LoadOrCreate(temp.FullName);
    using var listener = new TcpListener(IPAddress.Loopback, 0);
    listener.Start();
    string port = ((IPEndPoint)listener.LocalEndpoint).Port.ToString();
    string pin = certificate.GetCertHashString(HashAlgorithmName.SHA256);
    string key = Convert.ToHexString(RandomNumberGenerator.GetBytes(32));
    string id = Guid.NewGuid().ToString();
    using var client = Client(port, pin, key, id);
    client.Start();

    for (int attempt = 0; attempt < 2; attempt++)
    {
        using var socket = await listener.AcceptTcpClientAsync(ct);
        using var stream = new SslStream(socket.GetStream());
        await stream.AuthenticateAsServerAsync(new SslServerAuthenticationOptions { ServerCertificate = certificate }, ct);
        var header = await PacketHeader.ReadFromAsync(stream, ct);
        Check(header.Type == MessageType.Handshake && header.PayloadLength is > 0 and <= 65536, "Expected handshake.");
        byte[] payload = new byte[header.PayloadLength];
        await stream.ReadExactlyAsync(payload, ct);
        using var request = JsonDocument.Parse(payload);
        var token = HMACSHA256.HashData(Convert.FromHexString(key),
            Encoding.UTF8.GetBytes($"CrossSync-v2:{pin.ToLowerInvariant()}:{id}"));
        Check(request.RootElement.GetProperty("token").GetString() == Convert.ToHexStringLower(token), "Bad token.");
        Check(!Encoding.UTF8.GetString(payload).Contains(key, StringComparison.OrdinalIgnoreCase), "Key on wire.");
        await stream.WriteAsync(PacketHeader.BuildFrame(MessageType.Handshake, ProtocolFlags.None,
            JsonSerializer.SerializeToUtf8Bytes(new { version = 2, accepted = true, relay = true })), ct);
        await PacketHeader.WriteToAsync(stream, MessageType.Ping, ct: ct);
        Check((await PacketHeader.ReadFromAsync(stream, ct)).Type == MessageType.Pong, "Expected PONG.");
    }
}

async Task IntegrationTest(string port, string pin, string key)
{
    async Task Reject(string testPin, string testKey, string expected)
    {
        using var client = Client(port, testPin, testKey, Guid.NewGuid().ToString());
        var rejected = new TaskCompletionSource(TaskCreationOptions.RunContinuationsAsynchronously);
        client.RelayStateChanged += (s, _, _) => { if (s.StartsWith(expected)) rejected.TrySetResult(); };
        client.Start();
        await rejected.Task.WaitAsync(ct);
        Check(!client.IsClientConnected, "Unexpected client connection.");
    }
    await Reject(new string('0', 64), key, "TLS verification failed");
    await Reject(pin, Convert.ToHexString(RandomNumberGenerator.GetBytes(32)), "Login rejected");

    string destination = Guid.NewGuid().ToString();
    using var first = Client(port, pin, key, Guid.NewGuid().ToString());
    using var second = Client(port, pin, key, destination);
    using var third = Client(port, pin, key, Guid.NewGuid().ToString());
    var text = new TaskCompletionSource<string>(TaskCreationOptions.RunContinuationsAsynchronously);
    var image = new TaskCompletionSource<byte[]>(TaskCreationOptions.RunContinuationsAsynchronously);
    var received = new TaskCompletionSource<TransferItem>(TaskCreationOptions.RunContinuationsAsynchronously);
    var misrouted = new TaskCompletionSource(TaskCreationOptions.RunContinuationsAsynchronously);
    second.ClipboardTextReceived += (s, _) => text.TrySetResult(s);
    first.ClipboardImageReceived += (b, _) => image.TrySetResult(b);
    second.FileTransferCompleted += (transfer, _) => received.TrySetResult(transfer);
    third.FileTransferStarted += _ => misrouted.TrySetResult();
    first.Start();
    second.Start();
    third.Start();
    while (first.ConnectedDevices.Count != 2 || second.ConnectedDevices.Count != 2 || third.ConnectedDevices.Count != 2)
        await Task.Delay(50, ct);
    await first.SendClipboardTextAsync("Hello 🌏", ct: ct);
    Check(await text.Task.WaitAsync(ct) == "Hello 🌏", "Text mismatch.");
    byte[] png = Convert.FromBase64String("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jRZkAAAAASUVORK5CYII=");
    await second.SendClipboardImageAsync("image/png", png, ct);
    Check((await image.Task.WaitAsync(ct)).SequenceEqual(ClipboardImagePayload.Build("image/png", png)), "Image mismatch.");
    string source = Path.Combine(temp.FullName, "测试.bin");
    var bytes = RandomNumberGenerator.GetBytes(2 * ProtocolConstants.ChunkSize + 11);
    await File.WriteAllBytesAsync(source, bytes, ct);
    await first.SendFileAsync(source, first.ConnectedDevices.Single(d => d.DeviceId == destination), ct);
    var item = await received.Task.WaitAsync(ct);
    Check(item.Status == TransferStatus.Completed && File.ReadAllBytes(item.LocalPath).SequenceEqual(bytes), "File mismatch.");
    Check(!misrouted.Task.IsCompleted, "File sent to wrong device.");
}
