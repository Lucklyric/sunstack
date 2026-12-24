const me = await (await fetch('api/me')).json()
document.getElementById('who').textContent = `Signed in as ${me.login}, on ${me.host}`
