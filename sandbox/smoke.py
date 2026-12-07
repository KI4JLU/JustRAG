"""Checks the packages of the sandbox image, see the Dockerfile."""

import os

os.environ.setdefault("MPLBACKEND", "Agg")
os.environ.setdefault("MPLCONFIGDIR", "/tmp")
os.chdir("/work")

import matplotlib.pyplot as plt
import openpyxl
import pandas as pd
from scipy import stats

wb = openpyxl.Workbook()
for row in (["x", "y"], [1, 2.0], [2, 4.0], [3, 6.0]):
    wb.active.append(row)
wb.save("input.xlsx")

df = pd.read_excel("input.xlsx")
assert df["y"].sum() == 12
assert round(stats.linregress(df["x"], df["y"]).slope, 6) == 2

df.plot(x="x", y="y", title="Übersicht")
plt.savefig("chart.png")
with open("chart.png", "rb") as f:
    assert f.read(8) == b"\x89PNG\r\n\x1a\n"

df.to_excel("output.xlsx", index=False, engine="xlsxwriter")
assert pd.read_excel("output.xlsx").equals(df)

print("smoke ok")
