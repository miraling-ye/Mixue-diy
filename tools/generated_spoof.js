
(function(){
  var UA = "Mozilla/5.0 (Linux; Android 15; LGE-AN00 Build/HONORLGE-AN00; wv) AppleWebKit/537.36 (KHTML, like Gecko) Version/4.0 Chrome/150.0.7871.181 Mobile Safari/537.36mxsa_mxbc";
  var W = 377, H = 820, DPR = 3.25;
  function def(obj, name, value){
    try {
      Object.defineProperty(obj, name, {get: function(){ return value; },
                                         configurable: true});
    } catch(e){ try { obj[name] = value; } catch(e2){} }
  }
  function fakeUAData(mobile){
    var brands = [{brand:'Chromium', version:'150'},
                  {brand:'Google Chrome', version:'150'},
                  {brand:'Not?A_Brand', version:'24'}];
    return {
      brands: brands, mobile: mobile, platform: 'Android',
      getHighEntropyValues: function(hints){
        return Promise.resolve({
          architecture: 'arm', bitness: '64', model: 'LGE-AN00',
          platform: 'Android', platformVersion: '15.0.0',
          uaFullVersion: '150.0.7871.181', fullVersionList: brands,
          wow64: false, mobile: mobile, formFactors: ['Mobile']
        });
      },
      toJSON: function(){ return {brands: brands, mobile: mobile, platform:'Android'}; }
    };
  }
  // ---- navigator ----
  def(navigator, 'userAgent', UA);
  def(navigator, 'appVersion', UA.replace(/^Mozilla\/5\.0 /, ''));
  def(navigator, 'platform', "Linux armv81");
  def(navigator, 'vendor', "Google Inc.");
  def(navigator, 'maxTouchPoints', 5);
  def(navigator, 'hardwareConcurrency', 8);
  def(navigator, 'deviceMemory', 8);
  try { Object.defineProperty(navigator, 'languages', {get: function(){ return ["zh-CN", "en-US"]; }, configurable: true}); } catch(e){}
  try { Object.defineProperty(navigator, 'language', {get: function(){ return 'zh-CN'; }, configurable: true}); } catch(e){}
  try { Object.defineProperty(navigator, 'userAgentData', {get: function(){ return fakeUAData(true); }, configurable: true}); } catch(e){}
  // ---- screen / viewport ----
  def(screen, 'width', W); def(screen, 'height', H);
  def(screen, 'availWidth', W); def(screen, 'availHeight', H);
  def(screen, 'colorDepth', 24); def(screen, 'pixelDepth', 24);
  def(window, 'devicePixelRatio', DPR);
  def(window, 'innerWidth', W); def(window, 'innerHeight', H);
  def(window, 'outerWidth', W); def(window, 'outerHeight', H);
  try { Object.defineProperty(screen, 'orientation',
      {get: function(){ return {type:'portrait-primary', angle:0}; }, configurable: true}); } catch(e){}
  // ---- WebGL ----
  // 只在**原型层**改 getParameter；**绝不**自己新建 canvas/context
  // （每次新建都会让 Chrome 报 "Too many active WebGL contexts" 并丢旧上下文，
  //   阿里云 widget 的渲染会直接崩掉 —— 实测踩过）
  var GL_VENDOR = "WebKit", GL_RENDERER = "WebKit WebGL", GL_UNV = "Google Inc. (Qualcomm)", GL_UNR = "ANGLE (Qualcomm, Adreno (TM) 730, OpenGL ES 3.2)";
  (function(){
    if (window.__glPatched) return;
    window.__glPatched = true;
    function patch(proto){
      if(!proto || proto.__glPatched) return;
      proto.__glPatched = true;
      var getP = proto.getParameter;
      proto.getParameter = function(p){
        try {
          if (p === 0x1F00) return GL_VENDOR;          // VENDOR
          if (p === 0x1F01) return GL_RENDERER;        // RENDERER
          if (p === 0x9245) return GL_UNV;             // UNMASKED_VENDOR_WEBGL
          if (p === 0x9246) return GL_UNR;             // UNMASKED_RENDERER_WEBGL
        } catch(e){}
        return getP.apply(this, arguments);
      };
    }
    patch(window.WebGLRenderingContext && window.WebGLRenderingContext.prototype);
    patch(window.WebGL2RenderingContext && window.WebGL2RenderingContext.prototype);
  })();
  // ---- 其它移动端特征 ----
  try { Object.defineProperty(navigator, 'webdriver', {get: function(){ return false; }, configurable: true}); } catch(e){}
  // 移动端 Chromium 没有 window.chrome（实测真机两个浏览器都没有），删掉
  try { delete window.chrome; } catch(e){}
  try { Object.defineProperty(window, 'chrome', {get: function(){ return undefined; }, configurable: true}); } catch(e){}
})();
