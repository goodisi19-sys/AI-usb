package com.usaibrowser.bridge;

import android.app.Activity;
import android.content.Intent;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.widget.Button;
import android.widget.LinearLayout;
import android.widget.TextView;

public final class MainActivity extends Activity {
    private String session;
    private TextView status;
    private final Handler handler = new Handler(Looper.getMainLooper());
    private final Runnable refresh = new Runnable() {
        @Override public void run() {
            status.setText((BridgeService.running ? "Сервис запущен" : "Сервис остановлен")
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
            startForegroundService(new Intent(this, BridgeService.class).putExtra("session", session));
        });
        layout.addView(start);
        Button stop = new Button(this);
        stop.setText("Остановить");
        stop.setOnClickListener(view -> stopService(new Intent(this, BridgeService.class)));
        layout.addView(stop);
        setContentView(layout);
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
