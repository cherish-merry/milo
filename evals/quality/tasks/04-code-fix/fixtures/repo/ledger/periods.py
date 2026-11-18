import datetime


def month_range(day):
    """返回 day 所在月份的 (第一天, 最后一天)。"""
    first = day.replace(day=1)
    next_first = first.replace(month=first.month + 1)
    return first, next_first - datetime.timedelta(days=1)
