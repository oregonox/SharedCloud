/*
 * SPDX-FileCopyrightText: 2026 MesDrives contributors
 * SPDX-License-Identifier: GPL-3.0-only
 */

package com.chiller3.rsaf.files

import androidx.compose.foundation.Image
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.gestures.rememberTransformableState
import androidx.compose.foundation.gestures.transformable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.pager.HorizontalPager
import androidx.compose.foundation.pager.rememberPagerState
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.material3.Button
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.produceState
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clipToBounds
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.IntSize
import androidx.compose.ui.unit.dp
import com.chiller3.rsaf.R
import com.chiller3.rsaf.ui.AppScreen
import kotlinx.coroutines.CancellationException

private const val MAX_ZOOM = 8f
private const val DOUBLE_TAP_ZOOM = 3f

private sealed interface Loaded<out T> {
    data object Loading : Loaded<Nothing>

    data class Success<T>(val value: T) : Loaded<T>

    data class Failure(val message: String) : Loaded<Nothing>
}

/** Shows an image or a text inside the app, so its contents never leave it. */
@Composable
fun FileViewer(
    item: FileItem,
    images: List<FileItem>,
    onShow: (FileItem) -> Unit,
    onOpenWith: (FileItem) -> Unit,
    onBack: () -> Unit,
) {
    AppScreen(
        title = {
            Text(text = item.name, maxLines = 1, overflow = TextOverflow.MiddleEllipsis)
        },
        onBack = onBack,
        actions = {
            TextButton(onClick = { onOpenWith(item) }) {
                Text(text = stringResource(R.string.files_action_open_with))
            }
        },
    ) { params ->
        val modifier = Modifier.fillMaxSize()

        if (item.isImage) {
            ImagePager(item, images, onShow, onOpenWith, modifier)
        } else {
            TextViewer(item, onOpenWith, modifier.padding(params.contentPadding))
        }
    }
}

@Composable
private fun <T> rememberLoaded(item: FileItem, load: suspend () -> T): Loaded<T> {
    val context = LocalContext.current
    val tooLarge = stringResource(R.string.files_error_too_large)

    val state by produceState<Loaded<T>>(Loaded.Loading, item) {
        value = try {
            Loaded.Success(load())
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            Loaded.Failure(e.toFilesString(context))
        } catch (_: OutOfMemoryError) {
            Loaded.Failure(tooLarge)
        }
    }

    return state
}

@Composable
private fun <T> LoadedContent(
    loaded: Loaded<T>,
    onOpenWith: () -> Unit,
    modifier: Modifier = Modifier,
    content: @Composable (T) -> Unit,
) {
    Box(modifier = modifier, contentAlignment = Alignment.Center) {
        when (loaded) {
            Loaded.Loading -> CircularProgressIndicator()
            is Loaded.Failure -> Column(
                modifier = Modifier.padding(24.dp),
                horizontalAlignment = Alignment.CenterHorizontally,
                verticalArrangement = Arrangement.spacedBy(16.dp),
            ) {
                Text(text = loaded.message, textAlign = TextAlign.Center)
                Button(onClick = onOpenWith) {
                    Text(text = stringResource(R.string.files_action_open_with))
                }
            }
            is Loaded.Success -> content(loaded.value)
        }
    }
}

@Composable
private fun ImagePager(
    item: FileItem,
    images: List<FileItem>,
    onShow: (FileItem) -> Unit,
    onOpenWith: (FileItem) -> Unit,
    modifier: Modifier = Modifier,
) {
    // The folder may be refreshed while an image is shown.
    val pages = remember { images.ifEmpty { listOf(item) }.let { if (item in it) it else listOf(item) } }
    val pagerState = rememberPagerState(initialPage = pages.indexOf(item)) { pages.size }

    LaunchedEffect(pagerState.settledPage) {
        val current = pages[pagerState.settledPage]
        if (current != item) {
            onShow(current)
        }
    }

    HorizontalPager(state = pagerState, modifier = modifier, key = { pages[it].uri.toString() }) {
        val context = LocalContext.current
        val page = pages[it]
        val loaded = rememberLoaded(page) { ImageLoader.load(context, page) }

        LoadedContent(loaded, { onOpenWith(page) }, Modifier.fillMaxSize()) { bitmap ->
            ZoomableImage(bitmap, page.name)
        }
    }
}

@Composable
private fun ZoomableImage(bitmap: ImageBitmap, description: String) {
    var scale by remember { mutableFloatStateOf(1f) }
    var offset by remember { mutableStateOf(Offset.Zero) }
    var size by remember { mutableStateOf(IntSize.Zero) }

    fun zoomTo(newScale: Float, pan: Offset) {
        scale = newScale.coerceIn(1f, MAX_ZOOM)

        // Never move the image completely out of the screen.
        val maxX = size.width * (scale - 1) / 2
        val maxY = size.height * (scale - 1) / 2
        offset = Offset(
            (offset.x + pan.x).coerceIn(-maxX, maxX),
            (offset.y + pan.y).coerceIn(-maxY, maxY),
        )
    }

    val state = rememberTransformableState { _, zoom, pan, _ -> zoomTo(scale * zoom, pan) }

    Image(
        bitmap = bitmap,
        contentDescription = description,
        contentScale = ContentScale.Fit,
        modifier = Modifier
            .fillMaxSize()
            .clipToBounds()
            .onSizeChanged { size = it }
            .pointerInput(Unit) {
                detectTapGestures(onDoubleTap = {
                    zoomTo(if (scale > 1f) 1f else DOUBLE_TAP_ZOOM, Offset.Zero)
                })
            }
            // Swiping changes the page unless the image is enlarged.
            .transformable(state, canPan = { scale > 1f })
            .graphicsLayer {
                scaleX = scale
                scaleY = scale
                translationX = offset.x
                translationY = offset.y
            },
    )
}

@Composable
private fun TextViewer(
    item: FileItem,
    onOpenWith: (FileItem) -> Unit,
    modifier: Modifier = Modifier,
) {
    val context = LocalContext.current
    val loaded = rememberLoaded(item) { TextLoader.load(context, item) }

    LoadedContent(loaded, { onOpenWith(item) }, modifier) { lines ->
        SelectionContainer(modifier = Modifier.fillMaxSize()) {
            LazyColumn(modifier = Modifier.fillMaxSize().padding(horizontal = 16.dp)) {
                items(lines) { line ->
                    Text(
                        text = line,
                        modifier = Modifier.fillMaxWidth(),
                        fontFamily = FontFamily.Monospace,
                        style = MaterialTheme.typography.bodySmall,
                    )
                }
            }
        }
    }
}
