package top.poecurrency.swhelper

import android.content.Context
import android.graphics.Color
import android.os.Bundle
import android.view.inputmethod.InputMethodManager
import android.widget.Toast
import androidx.activity.SystemBarStyle
import androidx.activity.enableEdgeToEdge
import androidx.appcompat.app.AppCompatActivity
import androidx.core.content.ContextCompat
import androidx.core.view.ViewCompat
import androidx.core.view.WindowInsetsCompat
import androidx.core.view.updatePadding
import androidx.lifecycle.lifecycleScope
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch
import top.poecurrency.swhelper.data.SettingsStore
import top.poecurrency.swhelper.data.SettingsValidation
import top.poecurrency.swhelper.databinding.ActivitySettingsBinding
import top.poecurrency.swhelper.network.ConnectionTestResult
import top.poecurrency.swhelper.network.SearchApi

class SettingsActivity : AppCompatActivity() {
    private lateinit var binding: ActivitySettingsBinding
    private lateinit var settings: SettingsStore

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        enableEdgeToEdge(
            statusBarStyle = SystemBarStyle.dark(Color.TRANSPARENT),
            navigationBarStyle = SystemBarStyle.dark(Color.TRANSPARENT),
        )
        binding = ActivitySettingsBinding.inflate(layoutInflater)
        setContentView(binding.root)
        settings = SettingsStore(this)
        applyInsets()
        populate()

        binding.saveButton.setOnClickListener {
            saveSettings()
        }
        binding.testButton.setOnClickListener {
            testConnection()
        }
        binding.backButton.setOnClickListener {
            finish()
        }
    }

    private fun populate() {
        binding.urlInput.setText(settings.baseUrl)
        // Never show a saved token again; it is masked while typing and hidden after saving.
        binding.tokenInput.setText("")
        updateTokenHelper(settings.token.isNotBlank())
        binding.durationInput.setText(settings.durationSeconds.toString())
        binding.debugSwitch.isChecked = settings.debugSaveArtifacts
    }

    private fun updateTokenHelper(hasSavedToken: Boolean) {
        binding.tokenLayout.helperText = getString(
            if (hasSavedToken) {
                R.string.settings_token_helper_saved
            } else {
                R.string.settings_token_helper
            },
        )
    }

    private fun applyInsets() {
        val basePadding = (20 * resources.displayMetrics.density).toInt()
        ViewCompat.setOnApplyWindowInsetsListener(binding.settingsContent) { view, insets ->
            val bars = insets.getInsets(
                WindowInsetsCompat.Type.systemBars() or WindowInsetsCompat.Type.displayCutout(),
            )
            val ime = insets.getInsets(WindowInsetsCompat.Type.ime())
            view.updatePadding(
                left = basePadding + bars.left,
                top = basePadding + bars.top,
                right = basePadding + bars.right,
                bottom = basePadding + maxOf(bars.bottom, ime.bottom),
            )
            insets
        }
        ViewCompat.requestApplyInsets(binding.settingsContent)
    }

    private fun clearErrors() {
        binding.urlLayout.error = null
        binding.tokenLayout.error = null
        binding.durationLayout.error = null
    }

    private fun saveSettings() {
        clearErrors()
        val baseUrl = binding.urlInput.text?.toString()?.trim().orEmpty()
        val tokenInput = binding.tokenInput.text?.toString()?.trim().orEmpty()
        val durationText = binding.durationInput.text?.toString()?.trim().orEmpty()
        val hasSavedToken = settings.token.isNotBlank()

        var valid = true
        if (!SettingsValidation.isValidBaseUrl(baseUrl)) {
            binding.urlLayout.error = getString(R.string.settings_url_invalid)
            valid = false
        }
        if (tokenInput.isBlank() && !hasSavedToken) {
            binding.tokenLayout.error = getString(R.string.settings_token_missing)
            valid = false
        }
        val duration = SettingsValidation.parseDurationSeconds(durationText)
        if (duration == null) {
            binding.durationLayout.error = getString(R.string.settings_duration_invalid)
            valid = false
        }
        if (!valid || duration == null) return

        if (tokenInput.isNotBlank() && !settings.saveToken(tokenInput)) {
            binding.tokenLayout.error = getString(R.string.settings_token_save_failed)
            return
        }
        settings.baseUrl = baseUrl
        settings.durationSeconds = duration
        settings.debugSaveArtifacts = binding.debugSwitch.isChecked
        binding.urlInput.setText(settings.baseUrl)
        binding.tokenInput.setText("")
        updateTokenHelper(true)
        binding.durationInput.setText(settings.durationSeconds.toString())
        hideKeyboard()
        Toast.makeText(this, R.string.settings_saved, Toast.LENGTH_SHORT).show()
    }

    private fun testConnection() {
        clearErrors()
        val baseUrl = binding.urlInput.text?.toString()?.trim().orEmpty()
        val tokenInput = binding.tokenInput.text?.toString()?.trim().orEmpty()
        val token = tokenInput.ifBlank { settings.token }

        var valid = true
        if (!SettingsValidation.isValidBaseUrl(baseUrl)) {
            binding.urlLayout.error = getString(R.string.settings_url_invalid)
            valid = false
        }
        if (token.isBlank()) {
            binding.tokenLayout.error = getString(R.string.settings_token_missing)
            valid = false
        }
        if (!valid) return

        hideKeyboard()
        setTestingState(true)
        binding.testResultText.visibility = android.view.View.VISIBLE
        binding.testResultText.text = getString(R.string.settings_testing)
        binding.testResultText.setTextColor(
            ContextCompat.getColor(this, R.color.text_secondary),
        )

        lifecycleScope.launch {
            val result = try {
                SearchApi.testConnection(baseUrl, token)
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                ConnectionTestResult.Failure(e.message ?: "未知错误")
            }
            setTestingState(false)
            binding.testResultText.visibility = android.view.View.VISIBLE
            when (result) {
                ConnectionTestResult.Success -> {
                    binding.testResultText.text = getString(R.string.settings_test_ok)
                    binding.testResultText.setTextColor(
                        ContextCompat.getColor(this@SettingsActivity, R.color.success),
                    )
                }

                is ConnectionTestResult.Failure -> {
                    binding.testResultText.text = getString(
                        R.string.settings_test_failed,
                        result.reason,
                    )
                    binding.testResultText.setTextColor(
                        ContextCompat.getColor(this@SettingsActivity, R.color.error),
                    )
                }
            }
        }
    }

    private fun setTestingState(testing: Boolean) {
        binding.testButton.isEnabled = !testing
        binding.saveButton.isEnabled = !testing
    }

    private fun hideKeyboard() {
        val imm = getSystemService(Context.INPUT_METHOD_SERVICE) as? InputMethodManager
        imm?.hideSoftInputFromWindow(binding.root.windowToken, 0)
    }
}
