"use strict";

const session = location.pathname.split("/").pop();
const path = "/control/payments/" + encodeURIComponent(session);
const tokenInput = document.getElementById("token");
const details = document.getElementById("details");
const result = document.getElementById("result");
const outcomes = document.getElementById("outcomes");
let token = "";

async function request(method, outcome) {
  const options = {
    method,
    cache: "no-store",
    credentials: "omit",
    referrerPolicy: "no-referrer",
    headers: {"Authorization": "Bearer " + token},
  };
  if (outcome) {
    options.headers["Content-Type"] = "application/json";
    options.body = JSON.stringify({outcome});
  }
  const response = await fetch(path, options);
  const payload = await response.json();
  if (!response.ok) throw new Error(payload.error || "Local simulator request failed");
  return payload;
}

document.getElementById("load").addEventListener("click", async () => {
  token = tokenInput.value;
  tokenInput.value = "";
  outcomes.disabled = true;
  details.textContent = "";
  result.textContent = "";
  try {
    const payment = await request("GET");
    details.textContent =
      "Status: " + payment.status + "; amount (minor units): " + payment.amount_minor + " " +
      payment.currency + "; expires at: " + payment.expires_at;
    outcomes.disabled = false;
  } catch (error) {
    token = "";
    result.textContent = error.message;
  }
});

for (const button of outcomes.querySelectorAll("button")) {
  button.addEventListener("click", async () => {
    outcomes.disabled = true;
    result.textContent = "";
    try {
      const completed = await request("POST", button.value);
      result.textContent = "Published: " + completed.status + ". Check the usual BNPL API for processing.";
      token = "";
    } catch (error) {
      result.textContent = error.message;
    } finally {
      outcomes.disabled = !token;
    }
  });
}

window.addEventListener("pagehide", () => {
  token = "";
  tokenInput.value = "";
  outcomes.disabled = true;
});
