// Milo 手机 App 的原生外壳。界面是打进包里的网页（assets/app.html，源码在 ../web/src/mobile），
// 外壳只做网页做不了的事：扫电脑上的配对二维码、接住 milo://pair 链接、允许连同一网络里的电脑。
// 和电脑之间的连接、配对和端到端加密都在界面那一侧（web/src/mobile/link）。
import React, { useCallback, useEffect, useRef, useState } from 'react'
import { Keyboard, Modal, Platform, Pressable, StyleSheet, Text, View } from 'react-native'
import { SafeAreaProvider, useSafeAreaInsets } from 'react-native-safe-area-context'
import { WebView, type WebViewMessageEvent } from 'react-native-webview'
import { Asset } from 'expo-asset'
import { CameraView, useCameraPermissions } from 'expo-camera'
import * as Linking from 'expo-linking'
import * as Device from 'expo-device'
import { StatusBar } from 'expo-status-bar'
import * as Notifications from 'expo-notifications'
import Constants from 'expo-constants'
import * as FileSystem from 'expo-file-system/legacy'
import * as Sharing from 'expo-sharing'

// react-native-webview 的类型声明和当前 React 的类型对不上（属性被推成 never），运行没有问题：这里按通用组件用。
const Web = WebView as unknown as React.ComponentType<Record<string, unknown> & { ref?: React.Ref<WebView> }>

const isPairingLink = (url: string | null): url is string => !!url && url.toLowerCase().startsWith('milo://pair')

export default function App() {
  return <SafeAreaProvider><Shell /></SafeAreaProvider>
}

function Shell() {
  // 界面全屏铺开时，状态栏、底部手势条和键盘都会盖住内容：外壳按它们的高度让出位置，
  // 键盘弹出时输入框跟着上移。
  const insets = useSafeAreaInsets()
  const [keyboard, setKeyboard] = useState(0)
  useEffect(() => {
    // 键盘开始动的那一刻就让出位置；输入框跟着键盘滑动的动画在界面里做（web/src/mobile/PhoneWorkspace.tsx 的 useKeyboardFollow）。
    const show = Keyboard.addListener(Platform.OS === 'ios' ? 'keyboardWillShow' : 'keyboardDidShow', event => setKeyboard(event.endCoordinates.height))
    const hide = Keyboard.addListener(Platform.OS === 'ios' ? 'keyboardWillHide' : 'keyboardDidHide', () => setKeyboard(0))
    return () => { show.remove(); hide.remove() }
  }, [])
  const [page, setPage] = useState<string>()
  const [scanning, setScanning] = useState(false)
  const [permission, requestPermission] = useCameraPermissions()
  const web = useRef<WebView>(null)
  // 界面还没准备好时收到的配对内容先记着，准备好后再交过去。
  const ready = useRef(false), waiting = useRef<string | undefined>(undefined), scanned = useRef(false)

  useEffect(() => {
    Asset.fromModule(require('./assets/app.html')).downloadAsync().then(asset => setPage(asset.localUri || asset.uri))
  }, [])

  const deliver = useCallback((text: string) => {
    if (!ready.current) { waiting.current = text; return }
    web.current?.injectJavaScript(`window.dispatchEvent(new CustomEvent('milo-pair',{detail:${JSON.stringify(text)}}));true;`)
  }, [])

  useEffect(() => {
    void Linking.getInitialURL().then(url => { if (isPairingLink(url)) deliver(url) })
    const subscription = Linking.addEventListener('url', event => { if (isPairingLink(event.url)) deliver(event.url) })
    return () => subscription.remove()
  }, [deliver])

  // 往界面发一个事件；界面还没准备好时丢弃（通知地址下次启动还会再给，点通知进来的任务由下面单独记着）。
  const emit = useCallback((name: string, detail: unknown) => {
    web.current?.injectJavaScript(`window.dispatchEvent(new CustomEvent(${JSON.stringify(name)},{detail:${JSON.stringify(detail)}}));true;`)
  }, [])

  // 系统通知：项目配了推送（app.json 的 extra.eas.projectId，以及苹果 / 谷歌的推送凭据）才申请权限、取通知地址，
  // 交给界面，再由界面经加密通道登记到电脑上。没配时什么都不做，App 其余功能不受影响。
  const pushToken = useRef<string | undefined>(undefined), openTask = useRef<string | undefined>(undefined)
  useEffect(() => {
    const projectId = (Constants.expoConfig?.extra as { eas?: { projectId?: string } } | undefined)?.eas?.projectId
    if (!projectId) return
    let alive = true
    void (async () => {
      try {
        const current = await Notifications.getPermissionsAsync()
        const granted = current.granted || (await Notifications.requestPermissionsAsync()).granted
        if (!granted || !alive) return
        const token = (await Notifications.getExpoPushTokenAsync({ projectId })).data
        if (!alive) return
        pushToken.current = token
        if (ready.current) emit('milo-push', { token, platform: Platform.OS })
      } catch { /* 取不到通知地址（没有谷歌服务、没配凭据）时不打扰用户。 */ }
    })()
    // 点通知：回到那条通知说的任务。
    const subscription = Notifications.addNotificationResponseReceivedListener(response => {
      const id = (response.notification.request.content.data as { task_id?: string } | undefined)?.task_id
      if (typeof id !== 'string') return
      if (ready.current) emit('milo-open-task', id); else openTask.current = id
    })
    return () => { alive = false; subscription.remove() }
  }, [emit])

  async function onMessage(event: WebViewMessageEvent) {
    let message: { type?: string; name?: string; mime?: string; data?: string } = {}
    try { message = JSON.parse(event.nativeEvent.data) } catch { return }
    // 界面经加密通道取回的产出文件：写到 App 的缓存目录，再交给系统的分享 / 打开方式（存到文件、发给别的 App）。
    if (message.type === 'save' && typeof message.data === 'string') {
      try {
        const name = (message.name || 'file').replace(/[\\/:*?"<>|\u0000-\u001f]/g, '_').slice(-120) || 'file'
        const target = `${FileSystem.cacheDirectory}${name}`
        await FileSystem.writeAsStringAsync(target, message.data, { encoding: FileSystem.EncodingType.Base64 })
        if (await Sharing.isAvailableAsync()) await Sharing.shareAsync(target, { mimeType: message.mime, dialogTitle: name })
      } catch { /* 存不了或用户取消分享时不打扰。 */ }
      return
    }
    if (message.type !== 'scan') return
    if (!permission?.granted && !(await requestPermission()).granted) return
    scanned.current = false
    setScanning(true)
  }

  const device = JSON.stringify({ device: Device.deviceName || Device.modelName || 'Phone', platform: Platform.OS })
  // 键盘高度在 iOS 上已经含底部手势条那一截，安卓上不含。iOS 的网页视图还会自己把页面往上推一截来露出输入框，
  // 和外壳让出的位置叠在一起就成了输入框悬在半空、和键盘之间一大块空白：下面关掉它自己的滚动和内容偏移。
  const bottom = keyboard ? (Platform.OS === 'ios' ? keyboard : keyboard + insets.bottom) : insets.bottom
  return <View style={[styles.root, { paddingTop: insets.top, paddingBottom: bottom }]}>
    <StatusBar style="auto" />
    {page && <Web ref={web} style={styles.web} source={{ uri: page }} originWhitelist={['*']}
      allowFileAccess allowFileAccessFromFileURLs allowUniversalAccessFromFileURLs domStorageEnabled javaScriptEnabled mixedContentMode="always"
      setSupportMultipleWindows={false} overScrollMode="never" bounces={false} textZoom={100}
      scrollEnabled={Platform.OS !== 'ios'} automaticallyAdjustContentInsets={false} contentInsetAdjustmentBehavior="never" hideKeyboardAccessoryView
      injectedJavaScriptBeforeContentLoaded={`window.MILO_APP=${device};true;`}
      onLoadEnd={() => setTimeout(() => {
        ready.current = true
        if (waiting.current) { const text = waiting.current; waiting.current = undefined; deliver(text) }
        if (pushToken.current) emit('milo-push', { token: pushToken.current, platform: Platform.OS })
        if (openTask.current) { const id = openTask.current; openTask.current = undefined; emit('milo-open-task', id) }
      }, 600)}
      onMessage={(event: WebViewMessageEvent) => void onMessage(event)}
      // 界面只在本地文件里跑；对话里的外部链接交给系统浏览器。
      onShouldStartLoadWithRequest={(request: { url: string }) => {
        if (request.url.startsWith('file:') || request.url.startsWith('about:')) return true
        if (/^https?:/.test(request.url)) void Linking.openURL(request.url)
        return false
      }} />}
    <Modal visible={scanning} animationType="slide" onRequestClose={() => setScanning(false)}>
      <View style={styles.scanner}>
        <CameraView style={StyleSheet.absoluteFill} facing="back" barcodeScannerSettings={{ barcodeTypes: ['qr'] }}
          onBarcodeScanned={result => {
            if (scanned.current || !isPairingLink(result.data)) return
            scanned.current = true
            setScanning(false)
            deliver(result.data)
          }} />
        <Text style={styles.hint}>对准电脑上 Milo 设置 → 手机访问 里的二维码</Text>
        <Pressable accessibilityRole="button" style={styles.cancel} onPress={() => setScanning(false)}><Text style={styles.cancelText}>取消</Text></Pressable>
      </View>
    </Modal>
  </View>
}

const styles = StyleSheet.create({
  // 底色和界面的页面底色一致。
  root: { flex: 1, backgroundColor: '#f6f6f8' },
  web: { flex: 1, backgroundColor: '#f6f6f8' },
  scanner: { flex: 1, backgroundColor: '#000', justifyContent: 'flex-end', alignItems: 'center' },
  hint: { marginBottom: 24, paddingHorizontal: 24, color: '#fff', fontSize: 16, lineHeight: 24, textAlign: 'center' },
  cancel: { minWidth: 160, minHeight: 48, marginBottom: 48, borderRadius: 12, alignItems: 'center', justifyContent: 'center', backgroundColor: 'rgba(255,255,255,0.18)' },
  cancelText: { color: '#fff', fontSize: 16, fontWeight: '500' },
})
