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
import android.content.res.ColorStateList;
import android.graphics.Typeface;
import android.graphics.drawable.GradientDrawable;
import android.graphics.drawable.RippleDrawable;
import android.view.Gravity;
import android.view.View;
import android.widget.Button;
import android.widget.ImageView;
import android.widget.ScrollView;
import android.widget.LinearLayout;
import android.widget.TextView;

public final class MainActivity extends Activity {
    private static final int NOTIFICATIONS_REQUEST = 1;
    private String session;
    private TextView status;
    private TextView network;
    private TextView received;
    private TextView sent;
    private static final int BACKGROUND = 0xff101a2c;
    private static final int SURFACE = 0xff1c2b43;
    private static final int TEXT = 0xfff4f7ff;
    private static final int MUTED = 0xffb6c3d9;
    private static final int ACCENT = 0xff74f3d5;
    private final Handler handler = new Handler(Looper.getMainLooper());
    private final Runnable refresh = new Runnable() {
        @Override public void run() {
            boolean running = BridgeService.running;
            status.setText(running ? "Сервис запущен" : "Сервис остановлен");
            status.setTextColor(running ? ACCENT : TEXT);
            network.setText(networkStatus().trim() + BridgeService.diagnostic);
            received.setText(formatBytes(BridgeService.received.get()));
            sent.setText(formatBytes(BridgeService.sent.get()));
            handler.postDelayed(this, 1000);
        }
    };

    @Override protected void onCreate(Bundle state) {
        super.onCreate(state);
        session = getIntent().getStringExtra("session");
        ScrollView scroll = new ScrollView(this);
        scroll.setFillViewport(true);
        scroll.setBackgroundColor(BACKGROUND);
        LinearLayout layout = column();
        layout.setPadding(dp(24), dp(24), dp(24), dp(24));
        layout.setOnApplyWindowInsetsListener((view, insets) -> {
            view.setPadding(dp(24) + insets.getSystemWindowInsetLeft(),
                    dp(24) + insets.getSystemWindowInsetTop(),
                    dp(24) + insets.getSystemWindowInsetRight(),
                    dp(24) + insets.getSystemWindowInsetBottom());
            return insets;
        });
        scroll.addView(layout);
        ImageView icon = new ImageView(this);
        icon.setImageResource(R.drawable.ic_usb_ai);
        layout.addView(icon, new LinearLayout.LayoutParams(dp(64), dp(64)));
        add(layout, label("USB AI Bridge", 29, TEXT, true), 14);
        add(layout, label("Интернет телефона для браузера на ПК", 15, MUTED, false), 5);

        LinearLayout card = column();
        card.setPadding(dp(18), dp(16), dp(18), dp(18));
        card.setBackground(rounded(SURFACE, 22));
        status = label("", 20, TEXT, true);
        network = label("", 14, MUTED, false);
        card.addView(status);
        add(card, network, 6);
        add(layout, card, 22);

        LinearLayout traffic = new LinearLayout(this);
        received = metric(traffic, "Получено", false);
        sent = metric(traffic, "Отправлено", true);
        add(layout, traffic, 12);

        Button start = button("Запустить", ACCENT, BACKGROUND);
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
        add(layout, start, 24);
        Button stop = button("Остановить", SURFACE, TEXT);
        stop.setOnClickListener(view -> stopService(new Intent(this, BridgeService.class)));
        add(layout, stop, 8);
        setContentView(scroll);
    }

    private int dp(float value) {
        return Math.round(value * getResources().getDisplayMetrics().density);
    }

    private LinearLayout column() {
        LinearLayout view = new LinearLayout(this);
        view.setOrientation(LinearLayout.VERTICAL);
        return view;
    }

    private GradientDrawable rounded(int color, int radius) {
        GradientDrawable background = new GradientDrawable();
        background.setColor(color);
        background.setCornerRadius(dp(radius));
        return background;
    }

    private TextView label(String text, int size, int color, boolean bold) {
        TextView view = new TextView(this);
        view.setText(text);
        view.setTextSize(size);
        view.setTextColor(color);
        if (bold) view.setTypeface(Typeface.DEFAULT, Typeface.BOLD);
        return view;
    }

    private void add(LinearLayout layout, View view, int margin) {
        LinearLayout.LayoutParams params = new LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT, LinearLayout.LayoutParams.WRAP_CONTENT);
        params.topMargin = dp(margin);
        layout.addView(view, params);
    }

    private TextView metric(LinearLayout row, String name, boolean second) {
        LinearLayout tile = column();
        tile.setBackground(rounded(SURFACE, 18));
        tile.setPadding(dp(14), dp(13), dp(14), dp(13));
        tile.addView(label(name, 13, MUTED, false));
        TextView value = label("", 19, TEXT, true);
        add(tile, value, 4);
        LinearLayout.LayoutParams params = new LinearLayout.LayoutParams(0,
                LinearLayout.LayoutParams.WRAP_CONTENT, 1);
        if (second) params.setMarginStart(dp(10));
        row.addView(tile, params);
        return value;
    }

    private Button button(String title, int color, int foreground) {
        Button button = new Button(this);
        button.setText(title);
        button.setAllCaps(false);
        button.setTextSize(16);
        button.setTextColor(foreground);
        button.setGravity(Gravity.CENTER);
        button.setMinHeight(dp(52));
        button.setBackgroundTintList(null);
        button.setBackground(new RippleDrawable(ColorStateList.valueOf(0x337a9bbf),
                rounded(color, 16), null));
        return button;
    }

    private String formatBytes(long bytes) {
        if (bytes < 1024) return bytes + " Б";
        if (bytes < 1024L * 1024) return String.format(java.util.Locale.getDefault(), "%.1f КБ", bytes / 1024.0);
        if (bytes < 1024L * 1024 * 1024) {
            return String.format(java.util.Locale.getDefault(), "%.1f МБ", bytes / (1024.0 * 1024));
        }
        return String.format(java.util.Locale.getDefault(), "%.1f ГБ", bytes / (1024.0 * 1024 * 1024));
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
