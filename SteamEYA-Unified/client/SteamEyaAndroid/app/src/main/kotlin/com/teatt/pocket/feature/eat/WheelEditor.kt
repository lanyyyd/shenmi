package com.teatt.pocket.feature.eat

import androidx.compose.foundation.*
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.*
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.Dialog
import com.teatt.pocket.core.ApiException
import com.teatt.pocket.data.*
import kotlinx.coroutines.*

internal data class EditItem(val name:String="",val group:String="",val weight:String="1")
private fun EatWheel.rows()=items.map{EditItem(it.name,it.group,weightString(it.weight))}
private fun String.codepoints()=codePointCount(0,length)
private fun String.good(max:Int)=trim().codepoints() in 1..max && none { it.isISOControl() }

/** Memory-only, owned by the current authenticated page. A temporary window/pause never discards edits. */
internal class WheelDraft(val original:EatWheel){
    val base=mutableStateOf(original)
    val name=mutableStateOf(original.name)
    val visibility=mutableStateOf(original.visibility)
    val people=mutableStateOf(original.viewers.toSet())
    val auto=mutableStateOf(original.autoDishes)
    val excluded=mutableStateOf(original.excludedDishIds.toSet())
    val rows=mutableStateOf(original.rows().ifEmpty { if(original.id==0) listOf(EditItem()) else emptyList() })
}
@Composable
internal fun WheelEditor(token:String,draft:WheelDraft, current:EatWheel?, dishes:List<EatDish>, onDismiss:()->Unit,onSaved:(Int?)->Unit) {
    var base by draft.base
    var name by draft.name
    var visibility by draft.visibility
    var people by draft.people
    var auto by draft.auto
    var excluded by draft.excluded
    var rows by draft.rows
    var query by remember {mutableStateOf("")}; var dishQuery by remember{mutableStateOf("")}
    var pickUsers by remember {mutableStateOf(false)}; var pickDishes by remember {mutableStateOf(false)}
    var members by remember {mutableStateOf<List<EatUser>?>(null)}; var memberRetry by remember {mutableIntStateOf(0)}
    var err by remember {mutableStateOf("")}; var memberError by remember {mutableStateOf("")}
    var busy by remember {mutableStateOf(false)}; var removing by remember {mutableStateOf(false)}; var discard by remember {mutableStateOf(false)}
    var conflict by remember {mutableStateOf<EatWheel?>(null)}
    val latest=listOfNotNull(current,conflict).maxByOrNull{it.revision}
    val stale=latest!=null && latest.revision>base.revision
    val custom=base.kind=="custom";val drink=base.kind=="drink"
    val scope=rememberCoroutineScope()
    fun reload(w:EatWheel){base=w;name=w.name;visibility=w.visibility;people=w.viewers.toSet();auto=w.autoDishes;excluded=w.excludedDishIds.toSet();rows=w.rows();conflict=null;err=""}
    val changed = name != base.name || visibility != base.visibility || people != base.viewers.toSet() || auto != base.autoDishes ||
        excluded != base.excludedDishIds.toSet() || rows != base.rows() && !(base.id==0 && rows==listOf(EditItem()))
    val dismiss:()->Unit={if(!busy){if(changed)discard=true else onDismiss()}}
    LaunchedEffect(token,visibility,memberRetry) {
        if(visibility=="selected" && members==null) {
            memberError=""
            try{members=EatWheels.members(token)}
            catch(e:CancellationException){throw e}
            catch(e:Exception){memberError=e.message?:"获取成员失败"}
        }
    }
    val weights=remember(rows) { rows.map { units(it.weight) } }
    val total=weights.sumOf{it?:0L}
    val invalid=when{
        !name.good(40)->"名称须为 1–40 字"
        rows.size>120->"最多 120 项"
        rows.any{!it.name.good(60)}->"请为每项填写 1–60 字的名称"
        rows.map{it.name.trim().lowercase()}.distinct().size!=rows.size->"候选名称不能重复"
        drink && rows.any{it.group.isNotBlank() && (!it.group.good(16) || it.group.trim()=="全部" || '|' in it.group)}->"分类最多 16 字，不能含 | 或叫「全部」"
        custom && (rows.isEmpty() || weights.any{it==null} || total==0L)->"权重 0–10000，最多两位小数，至少一项大于 0"
        custom && visibility=="selected" && people.size !in 1..200->"请选择 1–200 位成员"
        else->null
    }
    suspend fun failure(e:Exception) {
        if(e is CancellationException) throw e
        when((e as? ApiException)?.code){
            403,404 -> { if(base.id!=0){onSaved(null);return} }
            409 -> {try{conflict=EatWheels.get(token,base.id)}catch(x:CancellationException){throw x}catch(x:Exception){
                if((x as? ApiException)?.code in listOf(403,404)){onSaved(null);return}
            }}
        }
        err=e.message?:"保存失败，草稿保留"
    }
    Dialog(onDismissRequest=dismiss) {
        Surface(shape=MaterialTheme.shapes.large){Column(Modifier.fillMaxWidth().heightIn(max=640.dp).padding(12.dp)) {
            Text(if(base.id==0) "新建自定义转盘" else "编辑转盘",style=MaterialTheme.typography.titleLarge)
            LazyColumn(Modifier.weight(1f,fill=false).fillMaxWidth(), verticalArrangement=Arrangement.spacedBy(8.dp),contentPadding=PaddingValues(vertical=8.dp)){
                item {
                    if(custom) OutlinedTextField(name,{name=it},label={Text("转盘名称")},singleLine=true,modifier=Modifier.fillMaxWidth())
                    else Text("${base.name} · 变更将同步给所有成员")
                }
                if(custom) item{
                    Text("谁可以看和使用？只有你能编辑。")
                    val opts=listOf("private" to "仅自己","public" to "所有成员","selected" to "指定用户名")
                    opts.forEach{(v,t)-> Row(Modifier.fillMaxWidth().clickable{visibility=v},verticalAlignment=Alignment.CenterVertically){RadioButton(visibility==v,null);Text(t,Modifier.padding(6.dp))} }
                    if(visibility=="selected"){
                        TextButton(onClick={query="";pickUsers=true}){Text("选择用户名（已选 ${people.size}）")}
                        members?.filter{it.id in people}?.let{Text(it.joinToString("、"){u->"@${u.username}"},style=MaterialTheme.typography.bodySmall)}
                    }
                }
                if(base.kind=="food") item{
                    Row(Modifier.fillMaxWidth().clickable{auto=!auto},verticalAlignment=Alignment.CenterVertically){Checkbox(auto,null);Text("自动加入店铺菜品")}
                    if(auto) TextButton(onClick={pickDishes=true}) { Text("管理菜品（已排除 ${excluded.size} 道）") }
                    Text("手动候选只给建议，不会生成任务。",style=MaterialTheme.typography.bodySmall)
                }
                if(custom) item{
                    Text("权重按比例换算。合计 100 即为精确百分比；0 不参与抽取。")
                    Text("合计权重：${weightString(total/100.0)}")
                    TextButton(enabled=rows.isNotEmpty(),onClick={rows=rows.map{it.copy(weight="1")}}){Text("全部设为等概率")}
                }
                itemsIndexed(rows){index,r->
                    fun change(new:EditItem){rows=rows.toMutableList().apply{this[index]=new}}
                    Column{
                        OutlinedTextField(r.name,{change(r.copy(name=it))},label={Text("候选 ${index+1}")},singleLine=true,modifier=Modifier.fillMaxWidth().testTag("wheel-option-$index"))
                        if(drink) OutlinedTextField(r.group,{change(r.copy(group=it))},label={Text("分类（留空为其他）")},singleLine=true,modifier=Modifier.fillMaxWidth())
                        if(custom) OutlinedTextField(r.weight,{change(r.copy(weight=it))},label={Text("权重 · 实际 ${weights[index]?.let{shareText(it,total)}?:"无效"}")},
                            singleLine=true,keyboardOptions=KeyboardOptions(keyboardType=KeyboardType.Decimal),modifier=Modifier.fillMaxWidth())
                        TextButton(onClick={rows=rows.filterIndexed{j,_->j!=index}}){Text("移除第 ${index+1} 项")}
                    }
                }
                item{OutlinedButton(onClick={rows=rows+EditItem()},enabled=rows.size<120){Text("＋ 添加候选（${rows.size}/120）")}}
                if(base.id!=0 && custom) item{TextButton(enabled=!busy && !stale,onClick={removing=true}){Text("删除这个转盘",color=MaterialTheme.colorScheme.error)}}
                if(stale && latest!=null) item{
                    Text("其他成员更新了转盘。你的草稿尚未提交。最新版 v${latest.revision}：${latest.name}",color=MaterialTheme.colorScheme.error)
                    Text(latest.items.joinToString("、"){ it.name + if(custom) "(${weightString(it.weight)})" else if(drink) "(${it.group})" else "" },style=MaterialTheme.typography.bodySmall)
                    if(base.kind=="food") Text("店铺菜品：${if(latest.autoDishes)"自动加入" else "不加入"}，已排除 ${latest.excludedDishIds.size} 道")
                    TextButton(onClick={reload(latest)}){Text("放弃草稿，载入最新版")}
                    TextButton(onClick={base=latest;conflict=null;err="请核对草稿，再按保存提交。"}){Text("保留草稿，基于最新版继续编辑")}
                }
            }
            if(invalid!=null||err.isNotEmpty()) Text(err.ifEmpty{invalid.orEmpty()},color=MaterialTheme.colorScheme.error,style=MaterialTheme.typography.bodySmall)
            Row(Modifier.fillMaxWidth(),horizontalArrangement=Arrangement.End){
                TextButton(onClick=dismiss,enabled=!busy){Text("取消")}
                Button(enabled=!busy && !stale && invalid==null,onClick={
                    if(!busy){
                        val w=base.copy(name=name.trim(),visibility=visibility,items=rows.mapIndexed{i,r->WheelItem(r.name.trim(),r.group.trim(),if(custom) weights[i]!!/100.0 else 1.0)},
                            viewers=if(visibility=="selected")people.toList() else emptyList(),autoDishes=auto,excludedDishIds=excluded.toList())
                        busy=true;err="";scope.launch{try{onSaved(EatWheels.save(token,w).id)}catch(e:Exception){failure(e)}finally{busy=false}}
                    }
                }){Text(if(busy)"保存中…" else "保存")}
            }
        }}
    }
    if(discard) AlertDialog(onDismissRequest={discard=false},title={Text("放弃未保存的改动？")},confirmButton={TextButton(onClick=onDismiss){Text("放弃")}},dismissButton={TextButton(onClick={discard=false}){Text("继续编辑")}})
    if(removing) AlertDialog(onDismissRequest={if(!busy)removing=false},title={Text("删除「${base.name}」？")},text={Text("所有可见成员将失去这个转盘，无法撤销。")},confirmButton={
        TextButton(enabled=!busy,onClick={if(!busy){busy=true;scope.launch{try{EatWheels.delete(token,base);onSaved(null)}catch(e:Exception){removing=false;failure(e)}finally{busy=false}}}}){Text("删除")}
    },dismissButton={TextButton(enabled=!busy,onClick={removing=false}){Text("取消")}})
    if(pickUsers) AlertDialog(onDismissRequest={pickUsers=false},title={Text("选择可见成员")},text={Column{
        OutlinedTextField(query,{query=it},label={Text("搜索用户名或昵称")},singleLine=true)
        if(memberError.isNotEmpty()){Text(memberError);TextButton(onClick={memberRetry++}){Text("重试")}}
        else if(members==null) CircularProgressIndicator()
        val filtered=members.orEmpty().filter{it.username.contains(query,true)||it.nickname.contains(query,true)}
        if(members!=null && filtered.isEmpty()) Text("没有匹配的成员")
        LazyColumn(Modifier.heightIn(max=300.dp)){items(filtered,key={it.id}){u->
            Row(Modifier.fillMaxWidth().clickable{if(u.id in people)people-=u.id else if(people.size<200)people+=u.id},verticalAlignment=Alignment.CenterVertically){
                Checkbox(u.id in people,null);Text("@${u.username}  ${u.nickname}",Modifier.padding(6.dp))
            }
        }}
    }},confirmButton={TextButton(onClick={pickUsers=false}){Text("完成")}})
    if(pickDishes) AlertDialog(onDismissRequest={pickDishes=false},title={Text("参与转盘的菜品")},text={Column{
        OutlinedTextField(dishQuery,{dishQuery=it},label={Text("搜索店铺或菜品")},singleLine=true)
        LazyColumn(Modifier.heightIn(max=300.dp)){items(dishes.filter{it.name.contains(dishQuery,true)||it.storeName.contains(dishQuery,true)},key={it.id}){d->
            Row(Modifier.fillMaxWidth().clickable{if(d.id in excluded)excluded-=d.id else excluded+=d.id},verticalAlignment=Alignment.CenterVertically){Checkbox(d.id !in excluded,null);Text("${d.name} · ${d.storeName}",Modifier.padding(6.dp))}
        }}
    }},confirmButton={TextButton(onClick={pickDishes=false}){Text("完成")}})
}
