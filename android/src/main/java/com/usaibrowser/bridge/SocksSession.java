package com.usaibrowser.bridge;

import java.io.DataInputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.InetAddress;
import java.net.InetSocketAddress;
import java.net.Socket;
import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;
import java.util.concurrent.atomic.AtomicLong;

final class SocksSession {
    static void run(Socket client, byte[] key, AtomicLong received, AtomicLong sent) throws IOException {
        client.setSoTimeout(6000);
        DataInputStream input = new DataInputStream(client.getInputStream());
        OutputStream output = client.getOutputStream();
        byte[] presented = new byte[key.length];
        input.readFully(presented);
        if (!MessageDigest.isEqual(key, presented)) return;
        output.write(1);

        if (input.readUnsignedByte() != 5) return;
        int methods = input.readUnsignedByte();
        boolean noAuth = false;
        for (int i = 0; i < methods; i++) {
            if (input.readUnsignedByte() == 0) noAuth = true;
        }
        output.write(new byte[]{5, (byte) (noAuth ? 0 : 255)});
        if (!noAuth || input.readUnsignedByte() != 5) return;
        int command = input.readUnsignedByte();
        if (input.readUnsignedByte() != 0) return;
        if (command != 1) { reply(output, 7); return; }
        int type = input.readUnsignedByte();
        InetAddress[] addresses;
        String host = null;
        byte[] address;
        if (type == 3) {
            address = read(input, input.readUnsignedByte());
            host = new String(address, StandardCharsets.US_ASCII);
        } else if (type == 1 || type == 4) {
            address = read(input, type == 1 ? 4 : 16);
        } else {
            reply(output, 8);
            return;
        }
        int port = input.readUnsignedShort();
        try {
            addresses = host == null ? new InetAddress[]{InetAddress.getByAddress(address)}
                    : InetAddress.getAllByName(host);
        } catch (IOException error) {
            reply(output, 4);
            return;
        }
        try (Socket destination = connect(addresses, port)) {
            if (destination == null) { reply(output, 5); return; }
            reply(output, 0);
            client.setSoTimeout(0);
            Thread upload = new Thread(() -> copy(client, destination, sent), "USB upload");
            upload.start();
            copy(destination, client, received);
        }
    }

    private static Socket connect(InetAddress[] addresses, int port) {
        if (port == 0) return null;
        for (InetAddress address : addresses) {
            // Avoid exposing services on the phone itself.
            if (address.isAnyLocalAddress() || address.isLoopbackAddress()
                    || address.isLinkLocalAddress() || address.isMulticastAddress()) continue;
            Socket socket = new Socket();
            try {
                socket.connect(new InetSocketAddress(address, port), 4000);
                return socket;
            } catch (IOException error) {
                close(socket);
            }
        }
        return null;
    }

    private static byte[] read(DataInputStream in, int length) throws IOException {
        byte[] value = new byte[length];
        in.readFully(value);
        return value;
    }

    private static void reply(OutputStream output, int status) throws IOException {
        output.write(new byte[]{5, (byte) status, 0, 1, 0, 0, 0, 0, 0, 0});
    }

    private static void copy(Socket source, Socket destination, AtomicLong counter) {
        try {
            InputStream input = source.getInputStream();
            OutputStream output = destination.getOutputStream();
            byte[] buffer = new byte[16384];
            int count;
            while ((count = input.read(buffer)) != -1) {
                output.write(buffer, 0, count);
                counter.addAndGet(count);
            }
            close(destination);
        } catch (IOException error) {
            close(source);
            close(destination);
        }
    }

    private static void close(Socket socket) {
        try { socket.close(); } catch (IOException ignored) {}
    }
}
