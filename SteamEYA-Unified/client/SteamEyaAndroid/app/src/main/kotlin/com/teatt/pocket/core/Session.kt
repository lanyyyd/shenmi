package com.teatt.pocket.core

import android.content.Context
import androidx.datastore.preferences.core.edit
import androidx.datastore.preferences.core.stringPreferencesKey
import androidx.datastore.preferences.preferencesDataStore
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.withContext
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock

/** 登录态快照。token 用于 REST（Bearer）与 WS（?jwt=）。 */
data class SessionState(
    val token: String = "",
    val userId: Int = 0,
    val username: String = "",
    val nickname: String = "",
    val avatar: String = "",
    val level: Int = 0,
    val title: String = "",
    val titleColor: String = ""
) {
    val loggedIn: Boolean get() = token.isNotBlank()

    /** 头像可能是相对路径（/uploads/avatars/x.jpg）。 */
    val avatarUrl: String? get() = Api.absolute(avatar)
}

private val Context.dataStore by preferencesDataStore(name = "pocket_session")

private object Keys {
    val TOKEN = stringPreferencesKey("token")
    val USER_ID = stringPreferencesKey("userId")
    val USERNAME = stringPreferencesKey("username")
    val NICKNAME = stringPreferencesKey("nickname")
    val AVATAR = stringPreferencesKey("avatar")
    val LEVEL = stringPreferencesKey("level")
    val TITLE = stringPreferencesKey("title")
    val TITLE_COLOR = stringPreferencesKey("titleColor")
}

object Session {

    private lateinit var appContext: Context

    private val writes = Mutex()
    private val _state = MutableStateFlow(SessionState())
    val state: StateFlow<SessionState> = _state

    fun init(context: Context) {
        appContext = context.applicationContext
        // 启动时同步读一次：首帧就要判断该显示登录页还是主界面。
        val snapshot = runBlocking {
            appContext.dataStore.data.first()
        }
        _state.value = SessionState(
            token = snapshot[Keys.TOKEN].orEmpty(),
            userId = snapshot[Keys.USER_ID]?.toIntOrNull() ?: 0,
            username = snapshot[Keys.USERNAME].orEmpty(),
            nickname = snapshot[Keys.NICKNAME].orEmpty(),
            avatar = snapshot[Keys.AVATAR].orEmpty(),
            level = snapshot[Keys.LEVEL]?.toIntOrNull() ?: 0,
            title = snapshot[Keys.TITLE].orEmpty(),
            titleColor = snapshot[Keys.TITLE_COLOR].orEmpty()
        )
    }

    /** 同步取 token：网络请求需要即时值。 */
    fun token(): String = _state.value.token

    suspend fun save(dto: LoginDto) = writes.withLock {
        val user = dto.user
        require(dto.accessToken.isNotBlank() && user.id > 0) { "登录信息无效" }
        val next = SessionState(dto.accessToken, user.id, user.username,
            user.nickname.ifBlank { user.username }, user.avatar, user.level, user.title, user.titleColor)
        // Persist before publishing a successful login/account switch.
        withContext(NonCancellable) {
            appContext.dataStore.edit { prefs ->
                prefs[Keys.TOKEN] = dto.accessToken
                prefs[Keys.USER_ID] = user.id.toString()
                prefs[Keys.USERNAME] = user.username
                prefs[Keys.NICKNAME] = next.nickname
                prefs[Keys.AVATAR] = user.avatar
                prefs[Keys.LEVEL] = user.level.toString()
                prefs[Keys.TITLE] = user.title
                prefs[Keys.TITLE_COLOR] = user.titleColor
            }
            _state.value = next
        }
    }

    /** Ignore a completed network request belonging to a different login generation. */
    suspend fun updateUser(user: UserDto, expectedToken: String = token()) = writes.withLock {
        val current = _state.value
        if (current.token != expectedToken || current.userId != user.id || !current.loggedIn) return@withLock
        val next = current.copy(nickname = user.nickname.ifBlank { user.username }, avatar = user.avatar,
            level = user.level, title = user.title, titleColor = user.titleColor)
        appContext.dataStore.edit { prefs ->
            prefs[Keys.NICKNAME] = next.nickname
            prefs[Keys.AVATAR] = next.avatar
            prefs[Keys.LEVEL] = next.level.toString()
            prefs[Keys.TITLE] = next.title
            prefs[Keys.TITLE_COLOR] = next.titleColor
        }
        _state.value = next
    }

    suspend fun updateNickname(nickname: String, expectedToken: String = token()) = writes.withLock {
        if (_state.value.token != expectedToken || !_state.value.loggedIn) return@withLock
        appContext.dataStore.edit { it[Keys.NICKNAME] = nickname }
        _state.value = _state.value.copy(nickname = nickname)
    }

    suspend fun updateAvatar(avatar: String, expectedToken: String = token()) = writes.withLock {
        if (_state.value.token != expectedToken || !_state.value.loggedIn) return@withLock
        appContext.dataStore.edit { it[Keys.AVATAR] = avatar }
        _state.value = _state.value.copy(avatar = avatar)
    }

    /** JWTs are stateless: web /api/logout does not revoke them. Local logout works offline. */
    suspend fun clear(expectedToken: String = token()) = writes.withLock {
        if (_state.value.token != expectedToken) return@withLock
        withContext(NonCancellable) {
            appContext.dataStore.edit { it.clear() }
            _state.value = SessionState()
        }
    }
}
