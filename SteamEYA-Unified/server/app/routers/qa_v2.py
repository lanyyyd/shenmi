"""QuickAnswer V2 接口。

部署位置：shenmi-server/server/app/routers/qa_v2.py
依赖文件：shenmi-server/server/app/qa_v2.py

和 V1 一样走 deps.get_current_user / require_admin，
课程权限、答案核验状态全部由服务端判断，客户端只能说自己选了哪门课。
"""
from __future__ import annotations

import logging
from typing import Optional

from fastapi import APIRouter, Body, Depends, HTTPException

from .. import qa_v2 as V2
from ..deps import get_current_user, require_admin

log = logging.getLogger("gateway.qa.v2")

router = APIRouter(prefix="/api/v2/qa", tags=["qa-v2"])

_IMAGE_MAX_CHARS = 8 * 1024 * 1024


# ============================================================ 用户端

@router.get("/courses")
def courses(user: dict = Depends(get_current_user)):
    return {"ok": True, "items": V2.list_courses(user)}


@router.post("/resolve")
def resolve(payload: dict = Body(...), user: dict = Depends(get_current_user)):
    try:
        return V2.resolve(payload, user)
    except Exception as exc:                       # noqa: BLE001
        log.exception("V2 resolve 失败")
        raise HTTPException(500, f"检索失败：{exc}")


@router.post("/transcribe")
def transcribe(payload: dict = Body(...), user: dict = Depends(get_current_user)):
    image = str(payload.get("image") or "").strip()
    if len(image) > _IMAGE_MAX_CHARS:
        raise HTTPException(413, "图片太大（base64 超过 8MB），客户端应先缩到 1600px 以内")

    if image and not image.startswith("data:image/"):
        raise HTTPException(400, "image 必须是 data:image/... 形式")

    return V2.transcribe(
        str(payload.get("course_id") or "").strip(),
        image,
        user,
        payload.get("model_id"),
    )


@router.post("/feedback")
def feedback(payload: dict = Body(...), user: dict = Depends(get_current_user)):
    try:
        return V2.feedback(payload, user)
    except Exception as exc:                       # noqa: BLE001
        log.exception("V2 feedback 失败")
        raise HTTPException(500, f"反馈失败：{exc}")


# ============================================================ 管理端

@router.get("/admin/courses")
def admin_courses(user: dict = Depends(require_admin)):
    return {"ok": True, "items": V2.admin_list_courses()}


@router.post("/admin/courses")
def admin_save_course(payload: dict = Body(...), user: dict = Depends(require_admin)):
    try:
        V2.save_course(
            course_id=str(payload.get("id") or "").strip(),
            name=str(payload.get("name") or "").strip(),
            enabled=bool(payload.get("enabled", True)),
            visibility=str(payload.get("visibility") or "all"),
            sort=int(payload.get("sort") or 0),
        )
    except ValueError as exc:
        raise HTTPException(400, str(exc))
    return {"ok": True}


@router.delete("/admin/courses/{course_id}")
def admin_delete_course(course_id: str, user: dict = Depends(require_admin)):
    return V2.delete_course(course_id)


@router.get("/admin/courses/{course_id}/grants")
def admin_list_grants(course_id: str, user: dict = Depends(require_admin)):
    return {"ok": True, "user_ids": V2.list_grants(course_id)}


@router.post("/admin/courses/{course_id}/grants")
def admin_set_grant(course_id: str, payload: dict = Body(...),
                    user: dict = Depends(require_admin)):
    try:
        user_id = int(payload.get("user_id") or 0)
    except (TypeError, ValueError):
        raise HTTPException(400, "user_id 不合法")
    if user_id <= 0:
        raise HTTPException(400, "user_id 不合法")

    V2.set_grant(course_id, user_id, bool(payload.get("allowed", True)))
    return {"ok": True, "user_ids": V2.list_grants(course_id)}


@router.get("/admin/questions")
def admin_questions(course_id: Optional[str] = None, status: Optional[str] = None,
                    limit: int = 100, user: dict = Depends(require_admin)):
    return {"ok": True, "items": V2.admin_list_questions(course_id, status, limit)}


@router.post("/admin/questions/{question_id}/review")
def admin_review(question_id: int, payload: dict = Body(...),
                 user: dict = Depends(require_admin)):
    revision_id = payload.get("revision_id")
    try:
        result = V2.review_question(
            question_id=question_id,
            status=str(payload.get("status") or "").strip(),
            admin_id=int(user["id"]),
            revision_id=int(revision_id) if revision_id else None,
            answer_option_ids=payload.get("answer_option_ids"),
        )
    except ValueError as exc:
        raise HTTPException(400, str(exc))
    return result


@router.get("/admin/feedback")
def admin_feedback(status: Optional[str] = None, limit: int = 100,
                   user: dict = Depends(require_admin)):
    return {"ok": True, "items": V2.admin_list_feedback(status, limit)}


@router.post("/admin/feedback/{feedback_id}")
def admin_handle_feedback(feedback_id: int, payload: dict = Body(...),
                          user: dict = Depends(require_admin)):
    try:
        return V2.handle_feedback(feedback_id, str(payload.get("action") or ""),
                                  int(user["id"]))
    except ValueError as exc:
        raise HTTPException(400, str(exc))


@router.get("/admin/stats")
def admin_stats(course_id: Optional[str] = None, user: dict = Depends(require_admin)):
    return V2.stats(course_id)
