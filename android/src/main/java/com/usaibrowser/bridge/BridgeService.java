package com.usaibrowser.bridge;

import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.app.Service;
import android.content.Intent;
import android.os.IBinder;

import java.io.IOException;
import java.net.InetAddress;
import java.net.InetSocketAddress;
import java.net.ServerSocket;
import java.net.Socket;
import java.nio.charset.StandardCharsets;
import java.util.HashSet;
import java.util.Set;
import java.util.concurrent.Semaphore;
import java.util.concurrent.atomic.AtomicLong;

public final class BridgeService extends Service {
    static volatile boolean running;
    static volatile String diagnostic = "";
    static final AtomicLong received = new AtomicLong();
    static final AtomicLong sent = new AtomicLong();
    private final Set<Socket> sockets = new HashSet<>();
    private final Semaphore capacity = new Semaphore(32);
    private volatile ServerSocket listener;

    @Override public IBinder onBind(Intent intent) { return null; }

    @Override public int onStartCommand(Intent intent, int flags, int startId) {
        String key = intent == null ? null : intent.getStringExtra("session");
        if (key == null || !key.matches("[0-9a-f]{64}")) {
            stopSelf();
            return START_NOT_STICKY;
        }
        NotificationManager manager = getSystemService(NotificationManager.class);
        manager.createNotificationChannel(new NotificationChannel("bridge", "USB AI Bridge",
                NotificationManager.IMPORTANCE_LOW));
        PendingIntent open = PendingIntent.getActivity(this, 0,
                new Intent(this, MainActivity.class), PendingIntent.FLAG_IMMUTABLE);
        startForeground(1, new Notification.Builder(this, "bridge")
                .setSmallIcon(android.R.drawable.ic_menu_share)
                .setContentTitle("USB AI Bridge")
                .setContentText("USB-прокси")
                .setContentIntent(open)
                .build());
        closeSession();
        diagnostic = "";
        try {
            ServerSocket server = new ServerSocket();
            try {
                server.bind(new InetSocketAddress(InetAddress.getByName("127.0.0.1"), 38471));
            } catch (IOException error) {
                server.close();
                throw error;
            }
            listener = server;
            running = true;
            new Thread(() -> listen(server, key.getBytes(StandardCharsets.US_ASCII)), "USB listener").start();
        } catch (IOException error) {
            diagnostic = "\nЛокальный порт 38471 недоступен";
            stopSelf();
        }
        return START_NOT_STICKY;
    }

    private void listen(ServerSocket server, byte[] key) {
        try {
            while (!server.isClosed()) {
                Socket client = server.accept();
                synchronized (sockets) {
                    if (listener != server || !capacity.tryAcquire()) {
                        client.close();
                        continue;
                    }
                    sockets.add(client);
                }
                new Thread(() -> {
                    try (Socket socket = client) {
                        SocksSession.run(socket, key, received, sent);
                    } catch (IOException ignored) {
                        // Never log destinations or traffic.
                    } finally {
                        synchronized (sockets) { sockets.remove(client); }
                        capacity.release();
                    }
                }, "USB session").start();
            }
        } catch (IOException ignored) {
            if (listener == server) stopSelf();
        }
    }

    private void closeSession() {
        synchronized (sockets) {
            ServerSocket server = listener;
            listener = null;
            running = false;
            if (server != null) {
                try { server.close(); } catch (IOException ignored) {}
            }
            for (Socket socket : sockets) {
                try { socket.close(); } catch (IOException ignored) {}
            }
        }
    }

    @Override public void onDestroy() {
        closeSession();
        super.onDestroy();
    }
}
