package webview
import ("testing";"strings";"time";"runtime";"unsafe";"golang.org/x/sys/windows";"github.com/nathabonfim59/fazai/internal/ui/webview/page/pagetest";"os")
func TestBisect(t *testing.T){
 moreArguments=" "+os.Getenv("FAZAI_LIVE_WEBVIEW_ARGS"); if err:=Load();err!=nil{t.Fatal(err)}; runtime.LockOSThread()
 class, title := windows.StringToUTF16Ptr("STATIC"), windows.StringToUTF16Ptr("x")
 hwnd,_,_:=procCreateWindow.Call(0,uintptr(unsafe.Pointer(class)),uintptr(unsafe.Pointer(title)),0x12CF0000,50,50,820,640,0,0,0,0)
 l:=&liveWindow{t:t,hwnd:hwnd,posts:make(chan func(),10000)}
 all:=strings.Split(strings.Split(pagetest.Listen(t).Page(),"<script type=module>")[0],"\n")
 for i:=range all { if strings.TrimSpace(all[i])==""{continue}
  st:=time.Now(); l.open(all[0]+"\n"+all[i]+"<script type=module>fazai.send('ok')</script>",""); ok:=l.pump(12*time.Second,func()bool{return len(l.messages)>0})
  t.Log(i,ok,time.Since(st).Round(time.Millisecond),l.states,Status(),all[i][:min(90,len(all[i]))]) }
 l.drop() }
