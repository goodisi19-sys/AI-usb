package com.usaibrowser.bridge;

import android.Manifest;
import android.app.Activity;
import android.content.pm.PackageManager;
import android.net.ConnectivityManager;
import android.net.NetworkCapabilities;
import android.os.Build;
import android.content.Intent;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.widget.Button;
import android.widget.LinearLayout;
import android.widget.TextView;

public final class MainActivity extends Activity {
    private static final int NOTIFICATIONS_REQUEST = 1;
    private String session;
    private TextView status;
    private final Handler handler = new Handler(Looper.getMainLooper());
    private final Runnable refresh = new Runnable() {
        @Override public void run() {
            status.setText((BridgeService.running ? "Сервис запущен" : "Сервис остановлен")
                    + networkStatus()
                    + BridgeService.diagnostic
                    + "\nПолучено: " + BridgeService.received.get() + " Б"
                    + "\nОтправлено: " + BridgeService.sent.get() + " Б");
            handler.postDelayed(this, 1000);
        }
    };

    @Override protected void onCreate(Bundle state) {
        super.onCreate(state);
        session = getIntent().getStringExtra("session");
        LinearLayout layout = new LinearLayout(this);
        layout.setOrientation(LinearLayout.VERTICAL);
        layout.setPadding(32, 32, 32, 32);
        status = new TextView(this);
        layout.addView(status);
        Button start = new Button(this);
        start.setText("Запустить");
        start.setOnClickListener(view -> {
            if (session == null || !session.matches("[0-9a-f]{64}")) {
                android.widget.Toast.makeText(this, "Сначала запустите USB AI Browser на ПК",
                        android.widget.Toast.LENGTH_SHORT).show();
                return;
            }
            if (Build.VERSION.SDK_INT >= 33
                    && checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED) {
                requestPermissions(new String[]{Manifest.permission.POST_NOTIFICATIONS}, NOTIFICATIONS_REQUEST);
            } else {
                startBridge();
            }
        });
        layout.addView(start);
        Button stop = new Button(this);
        stop.setText("Остановить");
        stop.setOnClickListener(view -> stopService(new Intent(this, BridgeService.class)));
        layout.addView(stop);
        setContentView(layout);
    }

    @Override protected void onNewIntent(Intent intent) {
        super.onNewIntent(intent);
        if (intent.hasExtra("session")) {
            setIntent(intent);
            session = intent.getStringExtra("session");
        }
    }

    @Override public void onRequestPermissionsResult(int requestCode, String[] permissions, int[] results) {
        super.onRequestPermissionsResult(requestCode, permissions, results);
        if (requestCode == NOTIFICATIONS_REQUEST && results.length > 0
                && results[0] == PackageManager.PERMISSION_GRANTED) {
            startBridge();
        }
    }

    private void startBridge() {
        startForegroundService(new Intent(this, BridgeService.class).putExtra("session", session));
    }

    private String networkStatus() {
        ConnectivityManager manager = getSystemService(ConnectivityManager.class);
        NetworkCapabilities capabilities = manager.getNetworkCapabilities(manager.getActiveNetwork());
        if (capabilities == null) return "\nАктивная сеть отсутствует";
        String status = capabilities.hasCapability(NetworkCapabilities.NET_CAPABILITY_VALIDATED)
                ? "\nAndroid подтвердил доступ к интернету"
                : "\nAndroid не подтвердил доступ к интернету";
        if (capabilities.hasTransport(NetworkCapabilities.TRANSPORT_VPN)) status += "\nAndroid сообщает об активном VPN";
        return status;
    }

    @Override protected void onStart() {
        super.onStart();
        handler.post(refresh);
    }

    @Override protected void onStop() {
        handler.removeCallbacks(refresh);
        super.onStop();
    }
}
