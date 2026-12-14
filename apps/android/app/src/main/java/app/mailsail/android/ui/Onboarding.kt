package app.mailsail.android.ui

import android.Manifest
import android.content.pm.PackageManager
import androidx.activity.compose.BackHandler
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.camera.core.CameraSelector
import androidx.camera.core.ImageAnalysis
import androidx.camera.core.Preview
import androidx.camera.lifecycle.ProcessCameraProvider
import androidx.camera.view.PreviewView
import androidx.compose.foundation.Image
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Cloud
import androidx.compose.material.icons.filled.Dns
import androidx.compose.material.icons.filled.QrCodeScanner
import androidx.compose.material3.Button
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalLifecycleOwner
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import androidx.compose.ui.viewinterop.AndroidView
import androidx.core.content.ContextCompat
import app.mailsail.android.MainActivity
import app.mailsail.android.R
import app.mailsail.android.core.AccountModel
import app.mailsail.android.core.ApiError
import app.mailsail.android.core.PairingLink
import app.mailsail.android.core.ServerAddress
import com.google.zxing.BarcodeFormat
import com.google.zxing.BinaryBitmap
import com.google.zxing.DecodeHintType
import com.google.zxing.MultiFormatReader
import com.google.zxing.PlanarYUVLuminanceSource
import com.google.zxing.common.HybridBinarizer
import kotlinx.coroutines.launch
import okhttp3.HttpUrl
import okhttp3.HttpUrl.Companion.toHttpUrl
import java.io.IOException
import java.util.concurrent.Executors

private const val DEFAULT_SERVER_URL = "https://cloud.mailsail.app/"

@Composable
fun OnboardingScreen(model: AccountModel, activity: MainActivity, onCancel: (() -> Unit)? = null) {
    var serverText by rememberSaveable { mutableStateOf("") }
    var serverUrl by rememberSaveable { mutableStateOf<String?>(DEFAULT_SERVER_URL) }
    val isDefaultServer = serverUrl?.equals(DEFAULT_SERVER_URL, ignoreCase = true) == true
    var email by rememberSaveable { mutableStateOf("") }
    var password by rememberSaveable { mutableStateOf("") }
    var code by rememberSaveable { mutableStateOf("") }
    var needsCode by rememberSaveable { mutableStateOf(false) }
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }
    var scanning by rememberSaveable { mutableStateOf(false) }
    val reason by model.signedOutReason.collectAsState()
    val scope = rememberCoroutineScope()
    val context = LocalContext.current

    if (scanning) {
        BackHandler { scanning = false }
        QrScanner(onCancel = { scanning = false }) { link ->
            scanning = false
            activity.pendingPairing.value = link
        }
        return
    }

    fun message(e: Exception): String = when {
        e is ServerAddress.Invalid -> context.getString(
            when (e.problem) {
                ServerAddress.Problem.EMPTY -> R.string.err_empty
                ServerAddress.Problem.INVALID -> R.string.err_invalid
                ServerAddress.Problem.INSECURE -> R.string.err_insecure
            },
        )
        e is IOException -> context.getString(R.string.err_unreachable)
        else -> e.message ?: e.javaClass.simpleName
    }

    fun next() {
        error = null
        busy = true
        scope.launch {
            try {
                val url = ServerAddress.parse(serverText)
                model.info(url)
                serverUrl = url.toString()
            } catch (e: Exception) {
                error = if (e is ApiError) context.getString(R.string.err_unreachable) else message(e)
            } finally {
                busy = false
            }
        }
    }

    fun signIn(server: HttpUrl) {
        error = null
        busy = true
        scope.launch {
            try {
                model.signIn(server, email.trim(), password, if (needsCode) code.trim() else null)
            } catch (e: ApiError) {
                if (e.code == "totp_required") needsCode = true else error = e.message
            } catch (e: Exception) {
                error = message(e)
            } finally {
                busy = false
            }
        }
    }

    // Adding one more account: back goes to the mail.
    onCancel?.let { BackHandler(onBack = it) }

    Column(
        Modifier
            .fillMaxSize()
            .safeDrawingPadding()
            .imePadding()
            .verticalScroll(rememberScrollState())
            .padding(horizontal = 20.dp),
        horizontalAlignment = Alignment.CenterHorizontally,
    ) {
        if (onCancel != null) {
            TextButton(onCancel, Modifier.align(Alignment.Start).testTag("cancelAddAccount")) { Text(stringResource(R.string.cancel)) }
        } else {
            Spacer(Modifier.height(48.dp))
        }
        Image(painterResource(R.drawable.ic_sail), null, Modifier.size(68.dp))
        Spacer(Modifier.height(14.dp))
        Text(stringResource(R.string.app_name), style = MaterialTheme.typography.headlineLarge, fontWeight = FontWeight.Bold)
        Spacer(Modifier.height(4.dp))
        Text(
            stringResource(R.string.tagline),
            style = MaterialTheme.typography.bodyMedium,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
            textAlign = TextAlign.Center,
        )
        Spacer(Modifier.height(28.dp))

        reason?.let {
            Surface(
                shape = RoundedCornerShape(16.dp),
                color = MaterialTheme.colorScheme.surfaceContainerLow,
                modifier = Modifier.fillMaxWidth().padding(bottom = 16.dp),
            ) {
                Text(
                    stringResource(
                        when (it) {
                            AccountModel.SignedOutReason.REVOKED -> R.string.reason_revoked
                            AccountModel.SignedOutReason.SIGNED_OUT -> R.string.reason_signed_out
                            AccountModel.SignedOutReason.DELETED -> R.string.reason_deleted
                        },
                    ),
                    Modifier.padding(14.dp).testTag("signedOutReason"),
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                    textAlign = TextAlign.Center,
                )
            }
        }

        Surface(
            shape = RoundedCornerShape(24.dp),
            color = MaterialTheme.colorScheme.surfaceContainerLow,
            modifier = Modifier.fillMaxWidth(),
        ) {
            Column(
                modifier = Modifier.padding(20.dp),
                verticalArrangement = Arrangement.spacedBy(12.dp),
                horizontalAlignment = Alignment.CenterHorizontally,
            ) {
                val fieldShape = RoundedCornerShape(14.dp)
                val server = serverUrl
                if (server == null) {
                    OutlinedTextField(
                        serverText, { serverText = it },
                        Modifier.fillMaxWidth().testTag("server"),
                        shape = fieldShape,
                        label = { Text(stringResource(R.string.server_address)) },
                        placeholder = { Text("mail.example.com") },
                        supportingText = { Text(stringResource(R.string.server_hint)) },
                        singleLine = true,
                        keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Uri, imeAction = ImeAction.Go, autoCorrectEnabled = false),
                    )
                    Button(
                        ::next,
                        Modifier.fillMaxWidth().height(48.dp).testTag("continue"),
                        shape = CircleShape,
                        enabled = !busy && serverText.isNotBlank(),
                    ) {
                        Text(stringResource(R.string.cont), fontWeight = FontWeight.SemiBold)
                    }
                    OutlinedButton(
                        { scanning = true },
                        Modifier.fillMaxWidth().height(46.dp).testTag("scan"),
                        shape = CircleShape,
                    ) {
                        Icon(Icons.Default.QrCodeScanner, null)
                        Spacer(Modifier.size(8.dp))
                        Text(stringResource(R.string.scan))
                    }
                    Text(
                        stringResource(R.string.scan_hint),
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                        textAlign = TextAlign.Center,
                    )
                } else {
                    val url = server.toHttpUrl()
                    if (!isDefaultServer) {
                        Row(
                            Modifier.fillMaxWidth(),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.SpaceBetween,
                        ) {
                            Text(url.host, style = MaterialTheme.typography.titleMedium, fontWeight = FontWeight.SemiBold)
                            TextButton({ serverText = url.host; serverUrl = null; needsCode = false; error = null }) {
                                Text(stringResource(R.string.other_server))
                            }
                        }
                    }
                    OutlinedTextField(
                        email, { email = it }, Modifier.fillMaxWidth().testTag("email"),
                        shape = fieldShape,
                        label = { Text(stringResource(R.string.email)) }, singleLine = true,
                        keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Email, imeAction = ImeAction.Next, autoCorrectEnabled = false),
                    )
                    OutlinedTextField(
                        password, { password = it }, Modifier.fillMaxWidth().testTag("password"),
                        shape = fieldShape,
                        label = { Text(stringResource(R.string.password)) }, singleLine = true,
                        visualTransformation = PasswordVisualTransformation(),
                        keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Password),
                    )
                    if (needsCode) {
                        OutlinedTextField(
                            code, { code = it }, Modifier.fillMaxWidth().testTag("totp"),
                            shape = fieldShape,
                            label = { Text(stringResource(R.string.totp)) }, singleLine = true,
                            keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.NumberPassword),
                        )
                    }
                    Spacer(Modifier.height(4.dp))
                    Button(
                        { signIn(url) },
                        Modifier.fillMaxWidth().height(48.dp).testTag("signIn"),
                        shape = CircleShape,
                        enabled = !busy && email.isNotBlank() && password.isNotEmpty(),
                    ) {
                        Text(stringResource(R.string.sign_in), fontWeight = FontWeight.SemiBold)
                    }
                    OutlinedButton(
                        { scanning = true },
                        Modifier.fillMaxWidth().height(46.dp).testTag("scan"),
                        shape = CircleShape,
                    ) {
                        Icon(Icons.Default.QrCodeScanner, null)
                        Spacer(Modifier.size(8.dp))
                        Text(stringResource(R.string.scan))
                    }
                }
                if (busy) CircularProgressIndicator(Modifier.padding(8.dp))
                error?.let {
                    Text(it, Modifier.testTag("error"), color = MaterialTheme.colorScheme.error, style = MaterialTheme.typography.bodySmall, textAlign = TextAlign.Center)
                }
            }
        }
        Spacer(Modifier.height(16.dp))
        if (isDefaultServer) {
            TextButton(
                onClick = { serverText = ""; serverUrl = null; needsCode = false; error = null },
                modifier = Modifier.testTag("customServer"),
            ) {
                Icon(Icons.Default.Dns, null, Modifier.size(16.dp), tint = MaterialTheme.colorScheme.onSurfaceVariant)
                Spacer(Modifier.size(6.dp))
                Text(stringResource(R.string.custom_server), color = MaterialTheme.colorScheme.onSurfaceVariant)
            }
        } else {
            TextButton(
                onClick = { serverUrl = DEFAULT_SERVER_URL; needsCode = false; error = null },
                modifier = Modifier.testTag("defaultServer"),
            ) {
                Icon(Icons.Default.Cloud, null, Modifier.size(16.dp), tint = MaterialTheme.colorScheme.onSurfaceVariant)
                Spacer(Modifier.size(6.dp))
                Text(stringResource(R.string.use_mailsail_cloud), color = MaterialTheme.colorScheme.onSurfaceVariant)
            }
        }
        Spacer(Modifier.height(24.dp))
    }
}

/** Scans the web app's sign-in QR code with the camera. */
@Composable
fun QrScanner(onCancel: () -> Unit, onLink: (PairingLink) -> Unit) {
    val context = LocalContext.current
    val owner = LocalLifecycleOwner.current
    var allowed by remember {
        mutableStateOf(ContextCompat.checkSelfPermission(context, Manifest.permission.CAMERA) == PackageManager.PERMISSION_GRANTED)
    }
    val ask = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { allowed = it; if (!it) onCancel() }
    if (!allowed) {
        DisposableEffect(Unit) {
            ask.launch(Manifest.permission.CAMERA)
            onDispose {}
        }
        return
    }
    val executor = remember { Executors.newSingleThreadExecutor() }
    DisposableEffect(Unit) { onDispose { executor.shutdown() } }
    var found by remember { mutableStateOf(false) }
    Box(Modifier.fillMaxSize()) {
        AndroidView(factory = { ctx ->
            val view = PreviewView(ctx)
            val future = ProcessCameraProvider.getInstance(ctx)
            future.addListener({
                val provider = future.get()
                val preview = Preview.Builder().build().also { it.surfaceProvider = view.surfaceProvider }
                val reader = MultiFormatReader().apply { setHints(mapOf(DecodeHintType.POSSIBLE_FORMATS to listOf(BarcodeFormat.QR_CODE))) }
                val analysis = ImageAnalysis.Builder().setBackpressureStrategy(ImageAnalysis.STRATEGY_KEEP_ONLY_LATEST).build()
                analysis.setAnalyzer(executor) { image ->
                    image.use {
                        val plane = it.planes[0]
                        val bytes = ByteArray(plane.buffer.remaining()).also(plane.buffer::get)
                        val source = PlanarYUVLuminanceSource(bytes, plane.rowStride, it.height, 0, 0, it.width, it.height, false)
                        val text = runCatching { reader.decodeWithState(BinaryBitmap(HybridBinarizer(source))).text }.getOrNull()
                        val link = text?.let(PairingLink::parse)
                        if (link != null && !found) {
                            found = true
                            ContextCompat.getMainExecutor(ctx).execute { onLink(link) }
                        }
                    }
                }
                provider.unbindAll()
                provider.bindToLifecycle(owner, CameraSelector.DEFAULT_BACK_CAMERA, preview, analysis)
            }, ContextCompat.getMainExecutor(ctx))
            view
        }, modifier = Modifier.fillMaxSize())
        Column(
            Modifier.align(Alignment.BottomCenter).safeDrawingPadding().padding(24.dp),
            horizontalAlignment = Alignment.CenterHorizontally,
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            Text(stringResource(R.string.scan), color = MaterialTheme.colorScheme.inverseOnSurface)
            Button(onCancel, shape = CircleShape) { Text(stringResource(R.string.cancel)) }
        }
    }
}
