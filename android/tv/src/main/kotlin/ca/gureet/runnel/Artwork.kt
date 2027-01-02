// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import android.content.Context
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.runtime.Composable
import androidx.compose.runtime.remember
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.unit.Dp
import ca.gureet.runnel.core.CardImage
import coil3.ImageLoader
import coil3.SingletonImageLoader
import coil3.compose.AsyncImage
import coil3.disk.DiskCache
import coil3.memory.MemoryCache
import coil3.network.okhttp.OkHttpNetworkFetcherFactory
import coil3.request.CachePolicy
import coil3.request.ImageRequest
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import okhttp3.OkHttpClient
import okio.Path.Companion.toOkioPath
import java.util.concurrent.TimeUnit

/** Immutable keys are server-generated hex, never arbitrary addresses or credentials. */
internal fun artworkUrl(address: String, image: CardImage, width: Int): String? {
    if (!image.key.matches(Regex("[0-9a-fA-F]{32}"))) return null
    val widths = image.widths.filter { it > 0 }.sorted()
    val chosen = widths.firstOrNull { it >= width } ?: widths.lastOrNull() ?: return null
    return "$address/api/v1/img/${image.key}/$chosen"
}

private fun artworkColor(value: String?, fallback: Color): Color =
    if (value != null && value.matches(Regex("#[0-9a-fA-F]{6}"))) {
        Color(0xff000000 or value.substring(1).toLong(16))
    } else fallback

/** The one loader. Clearing its caches needs it even when no image was loaded in this process. */
internal fun artworkLoader(context: Context): ImageLoader {
    SingletonImageLoader.setSafe {
        ImageLoader.Builder(context)
            .diskCache {
                DiskCache.Builder().directory(context.cacheDir.resolve("artwork").toOkioPath())
                    .maxSizeBytes(64L * 1024 * 1024).build()
            }
            .memoryCache { MemoryCache.Builder().maxSizePercent(context, 0.10).build() }
            .components {
                add(OkHttpNetworkFetcherFactory(callFactory = {
                    OkHttpClient.Builder().followRedirects(false).followSslRedirects(false)
                        .callTimeout(15, TimeUnit.SECONDS)
                        .addInterceptor { chain ->
                            chain.proceed(chain.request().newBuilder()
                                .header("X-Runnel-Client", "runnel-androidtv/${BuildConfig.VERSION_NAME} (android-tv)")
                                .build())
                        }.build()
                }))
            }.build()
    }
    return SingletonImageLoader.get(context)
}

/** Artwork shows what a person's libraries hold. A cache that cannot be cleared never stops a sign-out. */
internal suspend fun clearArtwork(context: Context) = withContext(Dispatchers.IO) {
    try {
        val loader = artworkLoader(context)
        loader.memoryCache?.clear()
        loader.diskCache?.clear()
    } catch (_: Exception) {
    }
}

/** [load] is false where the picture is out of view for now. Its color stands in for it. */
@Composable
internal fun Artwork(home: Home, image: CardImage?, width: Dp, modifier: Modifier = Modifier, load: Boolean = true) {
    val context = LocalContext.current.applicationContext
    val pixels = with(LocalDensity.current) { width.roundToPx() }
    val url = remember(home.server.address, image, pixels) { image?.let { artworkUrl(home.server.address, it, pixels) } }
    Box(modifier.clip(ControlShape).background(artworkColor(image?.color, LocalColors.current.surface4))) {
        if (url != null && load) {
            val loader = remember(context) { artworkLoader(context) }
            val request = remember(url, home.server.id, home.serverAway) {
                ImageRequest.Builder(context).data(url)
                    .diskCacheKey("${home.server.id}:$url")
                    .memoryCacheKey("${home.server.id}:$url")
                    .networkCachePolicy(if (home.serverAway) CachePolicy.DISABLED else CachePolicy.ENABLED)
                    .build()
            }
            // AsyncImage resolves the decode size from these fixed bounds. No crossfade or relayout.
            AsyncImage(request, null, imageLoader = loader, modifier = Modifier.fillMaxSize(),
                contentScale = ContentScale.Crop)
        }
    }
}
