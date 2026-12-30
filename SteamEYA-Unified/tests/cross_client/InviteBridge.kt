import com.teatt.pocket.core.*
import com.teatt.pocket.data.*
import kotlinx.coroutines.*
import kotlinx.serialization.encodeToString
import java.util.UUID
fun main(args:Array<String>)= runBlocking {
    Api.useLocalGatewayForTests(args[0])
    val account=Api.decode<LoginDto>(Api.postJson("/api/auth/register","""{"username":"native_invite_b","password":"Disposable-native-fixture"}"""))
    val token=account.accessToken
    check(token.isNotBlank() && EatInvites.supported(token))
    println("READY "+account.user.id);System.out.flush()
    try {
        while(true) {
            val cmd=readlnOrNull()?.split(" ",limit=3) ?: break
            if(cmd[0]=="exit")break
            try {
                val out=when(cmd[0]) {
                    "get" -> EatInvites.get(token,cmd[1].toLong())
                    "join" -> EatInvites.join(token,cmd[1].toLong())
                    "leave" -> EatInvites.leave(token,cmd[1].toLong())
                    "revoke" -> EatInvites.revoke(token,cmd[1].toLong())
                    "group" -> EatInvites.create(token,"drink",cmd[1],null,null,UUID.randomUUID().toString())
                    "private" -> EatInvites.create(token,"food",cmd[2],null,EatInvites.members(token).single {it.username==cmd[1]}.id,UUID.randomUUID().toString())
                    else -> error("unexpected command")
                }
                println(Api.format.encodeToString(out))
            } catch(e: ApiException) {
                println("HTTP "+e.code)
            };System.out.flush()
        }
    } finally {
        Api.useLocalGatewayForTests(null)
        Api.http.dispatcher.executorService.shutdown()
        Api.http.connectionPool.evictAll()
    }
}
