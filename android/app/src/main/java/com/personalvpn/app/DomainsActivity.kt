package com.personalvpn.app

import android.content.Context
import android.os.Bundle
import android.widget.Button
import android.widget.EditText
import android.widget.LinearLayout
import android.widget.ScrollView
import android.widget.TextView
import android.widget.Toast
import androidx.activity.ComponentActivity

// DomainsActivity: shows bypass domains (server-provided + custom),
// lets the user edit the custom list.
class DomainsActivity : ComponentActivity() {

    private val prefs by lazy { getSharedPreferences("myvpn", Context.MODE_PRIVATE) }
    private lateinit var edit: EditText

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        title = "Сайты в обход VPN"

        val root = LinearLayout(this).apply { orientation = LinearLayout.VERTICAL; setPadding(32, 32, 32, 32) }

        val serverLabel = TextView(this).apply {
            text = "От сервера (нельзя редактировать):"
            textSize = 14f
        }
        val serverList = TextView(this).apply {
            textSize = 13f
            setPadding(0, 8, 0, 16)
            text = MyVpnService.serverDomains.joinToString("\n").ifEmpty { "—" }
        }

        val customLabel = TextView(this).apply {
            text = "Свои сайты (по одному на строку):"
            textSize = 14f
        }
        edit = EditText(this).apply {
            setLines(8)
            gravity = android.view.Gravity.TOP
            setText(prefs.getString("custom_domains", ""))
        }

        val saveBtn = Button(this).apply {
            text = "Сохранить (и перезапустите VPN)"
            setOnClickListener {
                prefs.edit().putString("custom_domains", edit.text.toString()).apply()
                Toast.makeText(this@DomainsActivity, "Сохранено. Перезапустите VPN.", Toast.LENGTH_LONG).show()
                finish()
            }
        }

        // Server list scrolls; input and button stay pinned at the bottom,
        // above the keyboard.
        val serverScroll = ScrollView(this).apply { addView(serverList) }
        edit.minLines = 3
        edit.maxLines = 5

        root.addView(serverLabel)
        root.addView(serverScroll, LinearLayout.LayoutParams(LinearLayout.LayoutParams.MATCH_PARENT, 0, 1f))
        root.addView(customLabel)
        root.addView(edit)
        root.addView(saveBtn)
        setContentView(root)
    }
}
