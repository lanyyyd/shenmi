package com.teatt.pocket.feature.eat

import android.content.Context
import androidx.compose.animation.core.*
import androidx.compose.foundation.*
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.graphics.drawscope.rotate
import androidx.compose.ui.draw.drawWithCache
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.drawText
import androidx.compose.ui.text.rememberTextMeasurer
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.*
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import androidx.lifecycle.compose.LocalLifecycleOwner
import com.teatt.pocket.core.ApiException
import com.teatt.pocket.core.Session
import com.teatt.pocket.data.*
import com.teatt.pocket.ui.LocalBarInset
import com.teatt.pocket.ui.motion.LocalMotion
import com.teatt.pocket.ui.motion.tapFeedback
import kotlinx.coroutines.*
import java.time.LocalDate

@Composable
internal fun WheelPage(token: String, topInset: Dp, refreshTick: Int, active: Boolean, onToast: (String) -> Unit) {
    val lifecycle = LocalLifecycleOwner.current.lifecycle
    var resumed by remember(lifecycle) { mutableStateOf(lifecycle.currentState.isAtLeast(Lifecycle.State.RESUMED)) }
    DisposableEffect(lifecycle) {
        val observer = LifecycleEventObserver { _, _ -> resumed = lifecycle.currentState.isAtLeast(Lifecycle.State.RESUMED) }
        lifecycle.addObserver(observer); onDispose { lifecycle.removeObserver(observer) }
    }
    // Leave no private wheel on an obscured account screen; fresh load on resume.
    key(token) { WheelSurface(token, topInset, refreshTick, active && resumed, onToast) }
}

@Composable
private fun WheelSurface(token: String, topInset: Dp, refreshTick: Int, foreground:Boolean, onToast: (String) -> Unit) {
    var catalog by remember { mutableStateOf<WheelList?>(null) }
    var selected by remember { mutableIntStateOf(0) }
    var group by remember { mutableStateOf("") }
    var edit by remember { mutableStateOf<WheelDraft?>(null) }
    val activation=remember(foreground){Any()}
    var validated by remember {mutableStateOf<Any?>(null)}
    var error by remember { mutableStateOf<String?>(null) }
    var tick by remember { mutableIntStateOf(0) }
    var state by remember { mutableStateOf<EatTaskState?>(null) }
    var rejoin by remember { mutableStateOf(false) }
    var joining by remember { mutableStateOf(false) }
    var wheelMenu by remember { mutableStateOf(false) }
    var groupsMenu by remember { mutableStateOf(false) }
    val scope = rememberCoroutineScope()
    val context = LocalContext.current
    val account = Session.state.value.userId
    val prefs = remember(account) { context.getSharedPreferences("eat_drinks_v2", Context.MODE_PRIVATE) }
    val pref = EatTaskSeen.accountKey(account)
    var day by remember { mutableStateOf(LocalDate.now().toString()) }
    var todayDrink by remember { mutableStateOf("") }
    LaunchedEffect(token, refreshTick, tick,activation) {
        if(!foreground) return@LaunchedEffect
        while (isActive) {
            day = LocalDate.now().toString()
            todayDrink = if (prefs.getString("$pref:date", null) == day) prefs.getString("$pref:drink", "").orEmpty() else ""
            try {
                val next = EatWheels.list(token); ensureActive()
                if (next.wheels.none { it.kind == "food" } || next.wheels.none { it.kind == "drink" })
                    throw IllegalStateException("服务端尚未提供新版饮食转盘，请升级网关。")
                catalog = next; validated=activation
                if (next.wheels.none { it.id == selected }) {
                    selected = next.wheels.first().id; group = ""
                }
                if (edit?.original?.id?.let { it != 0 && next.wheels.none { w -> w.id == it && w.editable } } == true) {
                    edit = null; onToast("转盘已移除或权限发生变化")
                }
                val w = next.wheels.firstOrNull { it.id == selected }
                if (group.isNotEmpty() && w?.items?.none { it.group == group } != false) group = ""
                error = null
            } catch (e: CancellationException) { throw e }
            catch (e: Exception) {
                error = if ((e as? ApiException)?.code in listOf(404,405)) "服务端暂不支持新版转盘。请升级网关；不会使用旧版直接写任务的接口。" else e.message ?: "读取转盘失败"
                if ((e as? ApiException)?.code in listOf(401,403,404,405)) { catalog = null; edit = null; state = null }
            }
            try { state = EatApi.task(token); ensureActive() } catch (e: CancellationException) { throw e } catch (_: Exception) {}
            delay(5_000)
        }
    }
    if(!foreground) return
    val shownCatalog=catalog.takeIf{validated===activation}
    val w = shownCatalog?.wheels?.find { it.id == selected }
    val dishes = shownCatalog?.dishes.orEmpty()
    Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState())
        .padding(start=16.dp, end=16.dp, top=topInset+8.dp, bottom=LocalBarInset.current+20.dp), verticalArrangement=Arrangement.spacedBy(8.dp)) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Box(Modifier.weight(1f)) {
                OutlinedButton(onClick={ wheelMenu=true }, enabled=shownCatalog!=null) { Text((w?.name ?: "选择转盘") + " ▾", maxLines=2) }
                DropdownMenu(expanded=wheelMenu, onDismissRequest={wheelMenu=false}, modifier=Modifier.heightIn(max=350.dp)) {
                    shownCatalog?.wheels?.forEach { option -> DropdownMenuItem(text={ Text(option.name + if (option.kind=="custom" && option.ownerName.isNotBlank()) " · @${option.ownerName}" else "") },
                        onClick={selected=option.id; group=""; wheelMenu=false}) }
                }
            }
            TextButton(onClick={ edit=WheelDraft(EatWheel()) }, enabled=shownCatalog!=null && error==null) { Text("新建") }
            if (w?.editable==true) TextButton(onClick={edit=WheelDraft(w)}, enabled=error==null) { Text("编辑") }
        }
        if (error!=null) {
            Text(error.orEmpty(), color=MaterialTheme.colorScheme.error)
            TextButton(onClick={tick++}) { Text("重新加载") }
        } else if (w==null) { CircularProgressIndicator() }
        if (w!=null && error==null) {
            Text(if(w.kind!="custom") "全体成员共用，可编辑候选项" else
                "${visibilityLabel(w.visibility)} · " + (if(w.editable) "我创建的转盘" else "创建者 @${w.ownerName} · 只读"),
                style=MaterialTheme.typography.bodySmall)
            if(w.kind=="drink") Box {
                OutlinedButton(onClick={groupsMenu=true}) { Text("分类：${group.ifEmpty { "全部" }} ▾") }
                DropdownMenu(expanded=groupsMenu,onDismissRequest={groupsMenu=false}) {
                    (listOf("")+w.items.map { it.group }.distinct().filter { it.isNotBlank() }).forEach { g ->
                        DropdownMenuItem(text={ Text(g.ifEmpty { "全部" }) },onClick={group=g; groupsMenu=false})
                    }
                }
            }
            val options = remember(w,dishes,group) { wedges(w,dishes,group) }
            // A revision, dish change, category or account switch disposes this spin's coroutine and its result.
            key(w.id,w.revision,options) {
                WheelRound(w,options,token,account,todayDrink,{ drink ->
                    val now = LocalDate.now().toString()
                    prefs.edit().putString("$pref:date",now).putString("$pref:drink",drink).apply()
                    todayDrink=drink; onToast("已记下今天的饮品")
                },{ state=it; tick++; onToast("已确认用餐任务") },onToast)
            }
            if(w.kind=="food") {
                val task=state?.task
                if(task!=null) Text("当前${if(task.global) "共享" else "个人"}任务：${task.storeName} · ${task.dishName}")
                if(state?.overridden==true) TextButton(onClick={rejoin=true}) { Text("重新跟随共享任务") }
            } else if(w.kind=="drink" && todayDrink.isNotBlank()) Text("我今天的饮品：$todayDrink（仅本机）")
        }
    }
    if(rejoin && shownCatalog!=null && state?.overridden==true) AlertDialog(onDismissRequest={if(!joining) rejoin=false},title={Text("恢复共享任务？")},text={Text("这将取消你今天单独选择的用餐任务，不影响其他成员。")},
        dismissButton={TextButton(enabled=!joining,onClick={rejoin=false}) { Text("取消") }},
        confirmButton={TextButton(enabled=!joining,onClick={joining=true; scope.launch {
            try { state=EatWheels.rejoin(token); rejoin=false; tick++ } catch(e:CancellationException){throw e} catch(e:Exception){onToast(e.message?:"恢复失败")} finally{joining=false}
        }}) {Text("恢复共享")} })
    if(shownCatalog!=null) edit?.let { draft -> key(draft.original.id) {
        WheelEditor(token,draft,shownCatalog.wheels.find{it.id==draft.original.id},dishes,{edit=null},{id ->
            edit=null; if(id!=null) selected=id; group=""; tick++
        })
    } }
}

private fun visibilityLabel(s:String)=when(s){"public"->"公开";"selected"->"指定成员可见";else->"仅自己可见"}

@Composable
private fun WheelRound(w:EatWheel, options:List<Wedge>, token:String, account:Int, todayDrink:String, onDrink:(String)->Unit, onConfirm:(EatTaskState)->Unit, onToast:(String)->Unit) {
    val pool=remember(options){slices(options)}
    var picked by remember { mutableStateOf<Slice?>(null) }
    var confirm by remember { mutableStateOf<EatTask?>(null) }
    var busy by remember { mutableStateOf(false) }
    var looking by remember { mutableStateOf(false) }
    var err by remember { mutableStateOf("") }
    var showOdds by remember { mutableStateOf(false) }
    // Personal, ephemeral share state for this exact draw. Wheel/version/account changes
    // already dispose WheelRound. Never carry a private result into another account.
    var drawNumber by remember { mutableIntStateOf(0) }
    var showShare by remember { mutableStateOf(false) }
    val shareKeys = remember(drawNumber) { InviteShareKeys() }
    val angle=remember{Animatable(0f)}
    val scope=rememberCoroutineScope(); val motion=LocalMotion.current; val haptic=tapFeedback()
    if(pool.isNotEmpty()) WheelFace(pool,{angle.value})
    else Text("当前没有可抽取的候选，请添加选项或换一个分类。")
    val landed=picked
    if(landed!=null && !busy) Text("抽到：${landed.wedge.name}" + if(landed.wedge.store.isNotBlank()) " · ${landed.wedge.store}" else "",style=MaterialTheme.typography.titleMedium)
    PrimaryButton(text=if(busy) "转动中…" else if(landed==null) "开始转盘" else "再抽一次", enabled=!busy && !looking && pool.isNotEmpty()) {
        if(busy) return@PrimaryButton
        val next=pick(pool,if(w.kind=="drink") landed?.wedge else null)
        busy=true; err=""; haptic()
        scope.launch {
            try {
                val dest=next.landing.toFloat()
                val delta=(dest-angle.value+360f)%360f
                if(motion.full) angle.animateTo(angle.value+1440f+delta,tween(2450,easing=CubicBezierEasing(.16f,.9f,.18f,1f)))
                angle.snapTo(dest); picked=next; drawNumber++
            } finally {busy=false}
        }
    }
    if(!busy && landed!=null) {
        val dishId=landed.wedge.dishId
        if(dishId!=null) OutlinedButton(enabled=!looking,onClick={
            looking=true; err=""; scope.launch {
                try { confirm=EatWheels.candidate(token,dishId=dishId) } catch(e:CancellationException){throw e} catch(e:Exception){err=e.message?:"菜品不可用"} finally{looking=false}
            }
        }) { Text("选择用餐范围并确认") }
        else if(w.kind=="drink") OutlinedButton(onClick={onDrink(landed.wedge.name)}, enabled=todayDrink!=landed.wedge.name) { Text(if(todayDrink==landed.wedge.name) "已记为今日饮品" else "就喝这个") }
        else Text("这是选择建议，不会生成用餐任务。",style=MaterialTheme.typography.bodySmall)
        OutlinedButton(onClick={showShare=true},enabled=!looking,modifier=Modifier.fillMaxWidth().testTag("open-invite-picker")) {
            Text("分享到聊天室")
        }
        if (showShare) InviteShareDialog(token, w.kind, landed.wedge, shareKeys,
            onDismiss={showShare=false}, onSent={ target ->
                showShare=false; onToast("邀请已发送至$target")
            })
    }
    if(err.isNotEmpty()) Text(err,color=MaterialTheme.colorScheme.error)
    if(w.kind=="custom") {
        TextButton(onClick={showOdds=!showOdds}){Text(if(showOdds) "收起各项概率" else "查看各项实际概率")}
        if(showOdds) { val total=pool.lastOrNull()?.total?:0L; options.forEach { Text("${it.name}   ${shareText(it.weight,total)}") } }
    }
    confirm?.let { CandidateDialog(token,account,it,{confirm=null},{s-> confirm=null; onConfirm(s)}) }
}

@Composable
internal fun CandidateDialog(token:String, account:Int, candidate:EatTask, onDismiss:()->Unit,onDone:(EatTaskState)->Unit) {
    var shared by remember {mutableStateOf(false)}; var busy by remember {mutableStateOf(false)}; var error by remember { mutableStateOf("") }
    val scope=rememberCoroutineScope(); val context=LocalContext.current
    AlertDialog(onDismissRequest={if(!busy) onDismiss()},title={Text(candidate.dishName)},text={Column{
        Text("${candidate.storeName} · ${priceText(candidate.price)}")
        Text("此刻还未写入任务。选好范围后确认：")
        listOf(false to "仅我今天吃",true to "更新大家的共享任务").forEach { (v,t) ->
            Row(Modifier.fillMaxWidth().clickable(enabled=!busy){shared=v},verticalAlignment=Alignment.CenterVertically){RadioButton(shared==v,onClick=null);Text(t,Modifier.padding(8.dp))}
        }
        if(shared) Text("这会替换当前共享菜品。",color=MaterialTheme.colorScheme.error)
        if(error.isNotEmpty()) Text(error,color=MaterialTheme.colorScheme.error)
    }},confirmButton={TextButton(enabled=!busy,onClick={
        if(!busy){busy=true; scope.launch {
            try { val saved=EatWheels.confirm(token,candidate.dishId,shared); saved.task?.let{EatTaskSeen.markSeen(context,account,it.id)}; onDone(saved) }
            catch(e:CancellationException){throw e} catch(e:Exception){error=e.message?:"未能确认；请查看当前任务再重试"} finally{busy=false}
        }}
    }){Text(if(busy)"保存中…" else "确认用餐")}},dismissButton={TextButton(enabled=!busy,onClick=onDismiss){Text("取消")}})
}

private val wheelColors=listOf(Color(0xFFDE791D),Color(0xFF8C5998),Color(0xFF237F90),Color(0xFFBD565C),Color(0xFF567EB3),Color(0xFF4B8C67))
@Composable
private fun WheelFace(pool:List<Slice>, angle:()->Float) {
    val measurer=rememberTextMeasurer()
    Box(Modifier.fillMaxWidth().aspectRatio(1f),contentAlignment=Alignment.Center) {
        Spacer(Modifier.fillMaxSize().graphicsLayer { rotationZ=angle() }.drawWithCache {
            val rad=size.minDimension/2f-8.dp.toPx()
            val center=Offset(size.width/2f,size.height/2f)
            val st=TextStyle(color=Color.White,fontSize=10.sp,fontWeight=FontWeight.SemiBold)
            val labels=pool.map { s -> if(s.end-s.start<12) null else measurer.measure(s.wedge.name.take(6),st) }
            onDrawBehind {
                pool.forEachIndexed { index,s ->
                    drawArc(wheelColors[index%wheelColors.size],(s.start-90).toFloat(),(s.end-s.start).toFloat(),true,
                        Offset(center.x-rad,center.y-rad),Size(rad*2,rad*2))
                    labels[index]?.let { label -> if (label.size.width<rad*.70f) rotate(((s.start+s.end)/2-90).toFloat(),center) {
                        drawText(label,topLeft=Offset(center.x+rad*.92f-label.size.width,center.y-label.size.height/2f))
                    } }
                }
            }
        })
        Surface(shape=CircleShape,color=MaterialTheme.colorScheme.surface){Text("抽",Modifier.padding(14.dp),style=MaterialTheme.typography.titleLarge)}
        Canvas(Modifier.align(Alignment.TopCenter).size(22.dp,26.dp)){drawPath(Path().apply{
            moveTo(0f,0f);lineTo(size.width,0f);lineTo(size.width/2,size.height);close()
        },Color(0xFFBC263C))}
    }
}
